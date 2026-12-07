package canvas

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"

	"github.com/godeps/gofig/canvas/wire"
)

type renderServer struct {
	wire.UnimplementedCanvasServer
	local   Backend
	tempDir string
	slots   chan struct{}
}

// NewServer 创建仅允许经双向 TLS 认证、按任务隔离的画布服务。
func NewServer(local Local, tempDir string, concurrency int, files TLSFiles) (*grpc.Server, error) {
	if err := CheckExecutable(local.Executable); err != nil {
		return nil, err
	}
	return newServer(local, tempDir, concurrency, files)
}

// NewNativeServer 创建接入原生 Go 画布并要求双向 TLS 的服务。
func NewNativeServer(native Native, tempDir string, concurrency int, files TLSFiles) (*grpc.Server, error) {
	if native.Renderer == nil || native.Font == "" {
		return nil, ErrUnavailable
	}
	if native.Fallback.Executable != "" {
		if err := CheckExecutable(native.Fallback.Executable); err != nil {
			return nil, err
		}
	}
	return newServer(native, tempDir, concurrency, files)
}

func newServer(local Backend, tempDir string, concurrency int, files TLSFiles) (*grpc.Server, error) {
	if concurrency < 1 || concurrency > 32 {
		return nil, fmt.Errorf("canvas gRPC concurrency must be 1..32")
	}
	config, err := files.config(true)
	if err != nil {
		return nil, err
	}
	base, err := filepath.Abs(tempDir)
	if err != nil {
		return nil, err
	}
	if info, err := os.Stat(base); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("canvas gRPC temporary directory is unavailable")
	}
	server := grpc.NewServer(
		grpc.Creds(credentials.NewTLS(config)),
		grpc.MaxRecvMsgSize(576<<10),
		grpc.MaxSendMsgSize(maxWireBytes),
		grpc.WaitForHandlers(true),
	)
	wire.RegisterCanvasServer(server, &renderServer{local: local, tempDir: base, slots: make(chan struct{}, concurrency)})
	probe := health.NewServer()
	probe.SetServingStatus(wire.Canvas_ServiceDesc.ServiceName, healthpb.HealthCheckResponse_SERVING)
	healthpb.RegisterHealthServer(server, probe)
	return server, nil
}

func (s *renderServer) Edit(stream wire.Canvas_EditServer) error {
	ctx := stream.Context()
	deadline, ok := ctx.Deadline()
	if !ok || time.Until(deadline) > maxDuration+time.Second {
		return status.Error(codes.InvalidArgument, "canvas stream requires a bounded deadline")
	}
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		return status.Error(codes.ResourceExhausted, "canvas worker is at capacity")
	}
	frame, err := stream.Recv()
	if err != nil {
		return err
	}
	start := frame.GetStart()
	skills, ok := skillsFromWire(start.GetSkills())
	if !ok || !validStart(start) {
		return status.Error(codes.InvalidArgument, "invalid canvas start")
	}
	if err := stream.Send(&wire.Response{Body: &wire.Response_Accepted{Accepted: &wire.Accepted{}}}); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(s.tempDir, "peek-grpc-canvas-")
	if err != nil {
		return status.Error(codes.Internal, "canvas workspace unavailable")
	}
	defer os.RemoveAll(dir)

	spec, err := receiveStart(stream, dir, start, skills)
	if err != nil {
		return err
	}
	session, initial, err := s.local.Open(ctx, spec)
	if err != nil {
		return processError(ctx, err)
	}
	defer session.Close()
	if err := sendResult(stream, initial); err != nil {
		return err
	}
	if initial.Baseline != nil {
		if err := sendArtifact(stream, spec.OutputDir, "baseline.fig", *initial.Baseline, maxFIG); err != nil {
			return err
		}
	}
	return serveCommands(stream, session, spec.OutputDir, dir)
}

func validStart(start *wire.Start) bool {
	if start == nil || start.Version != 1 || start.RunId == "" || len(start.RunId) > 200 ||
		start.MaxSteps < 2 || start.MaxSteps > 100 || len(start.SelectionIds) > 64 || len(start.References) > 3 {
		return false
	}
	if (start.InputFig != nil && !validBlob(start.InputFig, maxFIG)) || (start.InputFig == nil && len(start.SelectionIds) > 0) {
		return false
	}
	for _, id := range start.SelectionIds {
		if id == "" || len(id) > 128 {
			return false
		}
	}
	var size int64
	for _, ref := range start.References {
		if !validReference(ref) {
			return false
		}
		size += ref.Blob.Size
	}
	return size <= maxRefBytes
}

func validReference(ref *wire.Reference) bool {
	return ref != nil && ref.Name != "" && len(ref.Name) <= 800 && validBlob(ref.Blob, maxImage)
}

func receiveStart(stream wire.Canvas_EditServer, dir string, start *wire.Start, skills []Skill) (Spec, error) {
	spec := Spec{
		RunID: start.RunId, OutputDir: filepath.Join(dir, "output"), SelectionIDs: start.SelectionIds,
		Skills: skills, MaxSteps: int(start.MaxSteps),
	}
	if err := os.Mkdir(spec.OutputDir, 0700); err != nil {
		return spec, status.Error(codes.Internal, "canvas output directory unavailable")
	}
	if start.InputFig != nil {
		spec.InputPath = filepath.Join(dir, "input.fig")
		if err := readChunkedAsset(stream, spec.InputPath, start.InputFig, maxFIG); err != nil {
			return spec, err
		}
	}
	for i, ref := range start.References {
		received, err := receiveReference(stream, filepath.Join(dir, fmt.Sprintf("reference-%d", i)), ref)
		if err != nil {
			return spec, err
		}
		spec.References = append(spec.References, received)
	}
	return spec, nil
}

func skillsFromWire(input []*wire.Skill) ([]Skill, bool) {
	if len(input) > maxSkills {
		return nil, false
	}
	skills := make([]Skill, 0, len(input))
	for _, skill := range input {
		if skill == nil {
			return nil, false
		}
		skills = append(skills, Skill{
			Name: skill.Name, Description: skill.Description, Instructions: skill.Instructions,
		})
	}
	return skills, ValidateSkills(skills) == nil
}

func receiveReference(stream wire.Canvas_EditServer, path string, ref *wire.Reference) (Reference, error) {
	if !validReference(ref) {
		return Reference{}, status.Error(codes.InvalidArgument, "invalid canvas reference")
	}
	if err := readChunkedAsset(stream, path, ref.Blob, maxImage); err != nil {
		return Reference{}, err
	}
	return Reference{Path: path, Name: ref.Name, SHA256: ref.Blob.Sha256, Required: ref.Required}, nil
}

func readChunkedAsset(stream wire.Canvas_EditServer, path string, blob *wire.Blob, limit int64) error {
	err := receiveBlob(path, blob, limit, func() ([]byte, error) {
		frame, err := stream.Recv()
		if err != nil {
			return nil, err
		}
		return frame.GetChunk(), nil
	})
	if err == nil {
		return nil
	}
	if stream.Context().Err() != nil {
		return status.FromContextError(stream.Context().Err()).Err()
	}
	return status.Error(codes.InvalidArgument, "invalid or incomplete canvas asset")
}

func serveCommands(stream wire.Canvas_EditServer, session Session, out, dir string) error {
	assetAdded := false
	for {
		request, err := stream.Recv()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		cmd, err := decodeCommand(stream, request, dir, &assetAdded)
		if err != nil {
			return err
		}
		reply, err := session.Do(cmd)
		if err != nil {
			return processError(stream.Context(), err)
		}
		if err := sendResult(stream, reply); err != nil {
			return err
		}
		if cmd.Action == "finalize" {
			if reply.Error != "" {
				return nil
			}
			if err := sendArtifact(stream, out, "output.fig", reply.Output, maxFIG); err != nil {
				return err
			}
			return sendArtifact(stream, out, "preview.png", reply.Preview, maxImage)
		}
	}
}

func decodeCommand(stream wire.Canvas_EditServer, request *wire.Request, dir string, assetAdded *bool) (Command, error) {
	switch op := request.Operation.(type) {
	case *wire.Request_Tool:
		args := jsontext.Value(op.Tool.GetArgumentsJson())
		if name := op.Tool.GetName(); name != "" && len(name) <= 128 && len(args) <= 512<<10 && args.Kind() == '{' && args.IsValid() {
			return Command{Action: "tool", Name: name, Args: args}, nil
		}
	case *wire.Request_Preview:
		if text := op.Preview.GetExpectedText(); len(text) <= 512 {
			return Command{Action: "preview", ExpectedText: text}, nil
		}
	case *wire.Request_Finish:
		return Command{Action: "finalize"}, nil
	case *wire.Request_AddReference:
		if !*assetAdded {
			*assetAdded = true
			ref, err := receiveReference(stream, filepath.Join(dir, "generated-image"), op.AddReference)
			return Command{Action: "asset", Reference: &ref}, err
		}
	}
	return Command{}, status.Error(codes.InvalidArgument, "invalid canvas operation")
}

func sendResult(stream wire.Canvas_EditServer, reply Reply) error {
	result, err := encodeResult(reply)
	if err != nil {
		return status.Error(codes.DataLoss, "invalid canvas result")
	}
	return stream.Send(&wire.Response{Body: &wire.Response_Result{Result: result}})
}

func sendArtifact(stream wire.Canvas_EditServer, out, name string, artifact Artifact, limit int64) error {
	if artifact.Path != name {
		return status.Error(codes.DataLoss, "invalid canvas artifact")
	}
	err := sendBlob(filepath.Join(out, name), &wire.Blob{Size: artifact.Size, Sha256: artifact.SHA256}, limit,
		func(part []byte) error {
			return stream.Send(&wire.Response{Body: &wire.Response_Chunk{Chunk: part}})
		})
	if err != nil {
		return status.Error(codes.DataLoss, "canvas artifact transfer failed")
	}
	return nil
}

func processError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return status.FromContextError(ctx.Err()).Err()
	}
	if errors.Is(err, ErrProtocol) {
		return status.Error(codes.DataLoss, "canvas process returned an invalid response")
	}
	return status.Error(codes.Unavailable, "canvas process could not complete the operation")
}
