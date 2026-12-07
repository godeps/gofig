package canvas

import (
	"context"
	"errors"
	"io"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"google.golang.org/grpc"
	_ "google.golang.org/grpc/balancer/roundrobin"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"

	"github.com/godeps/gofig/canvas/wire"
)

// Remote 在任务之间共用一个 gRPC 通道；每个任务打开一条新的双向流。
type Remote struct {
	conn   *grpc.ClientConn
	client wire.CanvasClient
}

// NewRemote 连接使用双向 TLS 的远端画布。DNS 有多个节点时按流选择节点。
func NewRemote(target string, files TLSFiles) (*Remote, error) {
	host, port, err := net.SplitHostPort(strings.TrimPrefix(target, "dns:///"))
	number, portErr := strconv.Atoi(port)
	if err != nil || host == "" || portErr != nil || number < 1 || number > 65535 {
		return nil, errors.New("canvas gRPC target must be host:port or dns:///host:port")
	}
	tlsConfig, err := files.config(false)
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(target, "dns:///") {
		target = "dns:///" + target
	}
	conn, err := grpc.NewClient(target,
		grpc.WithTransportCredentials(credentials.NewTLS(tlsConfig)),
		grpc.WithDisableServiceConfig(),
		grpc.WithDefaultServiceConfig(`{"loadBalancingConfig":[{"round_robin":{}}]}`),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(maxWireBytes)),
		grpc.WithDisableRetry(),
	)
	if err != nil {
		return nil, err
	}
	return &Remote{conn: conn, client: wire.NewCanvasClient(conn)}, nil
}

// Close 关闭调度进程使用的远端通道。
func (p *Remote) Close() error { return p.conn.Close() }

type remoteSession struct {
	stream wire.Canvas_EditClient
	cancel context.CancelFunc
	output string
}

// Open 分块上传当前任务固定的 FIG 和参考图，再等待画布打开。
func (p *Remote) Open(ctx context.Context, spec Spec) (Session, Reply, error) {
	if ValidateSkills(spec.Skills) != nil {
		return nil, Reply{}, ErrProtocol
	}
	start := &wire.Start{Version: 1, RunId: spec.RunID, MaxSteps: uint32(spec.MaxSteps), SelectionIds: spec.SelectionIDs}
	for _, skill := range spec.Skills {
		start.Skills = append(start.Skills, &wire.Skill{
			Name: skill.Name, Description: skill.Description, Instructions: skill.Instructions,
		})
	}
	if spec.InputPath != "" {
		var err error
		start.InputFig, err = describeBlob(spec.InputPath, "", maxFIG)
		if err != nil {
			return nil, Reply{}, err
		}
	}
	for _, reference := range spec.References {
		blob, err := describeBlob(reference.Path, reference.SHA256, maxImage)
		if err != nil {
			return nil, Reply{}, err
		}
		start.References = append(start.References, &wire.Reference{Blob: blob, Name: reference.Name, Required: reference.Required})
	}
	ctx, cancel := context.WithTimeout(ctx, maxDuration)
	session, err := p.admit(ctx, start, spec.OutputDir)
	if err != nil {
		cancel()
		return nil, Reply{}, err
	}
	session.cancel = cancel
	reply, err := session.start(start, spec)
	if err != nil {
		session.Close()
		return nil, Reply{}, err
	}
	return session, reply, nil
}

func (p *Remote) admit(ctx context.Context, start *wire.Start, output string) (*remoteSession, error) {
	request := &wire.Request{Operation: &wire.Request_Start{Start: start}}
	for attempt := range 3 {
		stream, err := p.client.Edit(ctx)
		if err != nil {
			return nil, streamError(err)
		}
		err = stream.Send(request)
		// 服务满载时也可能先由 Send 返回 EOF，须从 Recv 读取最终状态。
		if err != nil && err != io.EOF {
			return nil, streamError(err)
		}
		frame, err := stream.Recv()
		if err == nil {
			if frame.GetAccepted() == nil {
				return nil, ErrProtocol
			}
			return &remoteSession{stream: stream, output: output}, nil
		}
		if status.Code(err) != codes.ResourceExhausted || attempt == 2 {
			return nil, streamError(err)
		}
		// 只重试明确拒收的任务；一旦节点接收，即固定到这一条流。
		timer := time.NewTimer(time.Duration(attempt+1) * 250 * time.Millisecond)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		}
	}
	return nil, ErrUnavailable
}

func (s *remoteSession) start(start *wire.Start, spec Spec) (Reply, error) {
	if start.InputFig != nil {
		if err := sendBlob(spec.InputPath, start.InputFig, maxFIG, s.sendChunk); err != nil {
			return Reply{}, err
		}
	}
	for i, ref := range start.References {
		if err := sendBlob(spec.References[i].Path, ref.Blob, maxImage, s.sendChunk); err != nil {
			return Reply{}, err
		}
	}
	reply, result, err := s.result()
	if err != nil {
		return Reply{}, err
	}
	if reply.Error != "" || result.Output != nil || result.Preview != nil ||
		(result.Baseline != nil) != (start.InputFig == nil) {
		return Reply{}, ErrProtocol
	}
	if result.Baseline != nil {
		baseline, err := s.receiveArtifact("baseline.fig", result.Baseline, maxFIG)
		if err != nil {
			return Reply{}, err
		}
		reply.Baseline = &baseline
	}
	return reply, nil
}

func (s *remoteSession) Do(cmd Command) (Reply, error) {
	var request *wire.Request
	switch cmd.Action {
	case "tool":
		request = &wire.Request{Operation: &wire.Request_Tool{Tool: &wire.ToolCall{Name: cmd.Name, ArgumentsJson: cmd.Args}}}
	case "preview":
		request = &wire.Request{Operation: &wire.Request_Preview{Preview: &wire.Preview{ExpectedText: cmd.ExpectedText}}}
	case "finalize":
		request = &wire.Request{Operation: &wire.Request_Finish{Finish: &wire.Finish{}}}
	case "asset":
		if cmd.Reference == nil {
			return Reply{}, ErrProtocol
		}
		blob, err := describeBlob(cmd.Reference.Path, cmd.Reference.SHA256, maxImage)
		if err != nil {
			return Reply{}, err
		}
		ref := &wire.Reference{Blob: blob, Name: cmd.Reference.Name, Required: cmd.Reference.Required}
		request = &wire.Request{Operation: &wire.Request_AddReference{AddReference: ref}}
	default:
		return Reply{}, ErrProtocol
	}
	if err := s.send(request); err != nil {
		return Reply{}, err
	}
	if reference := request.GetAddReference(); reference != nil {
		if err := sendBlob(cmd.Reference.Path, reference.Blob, maxImage, s.sendChunk); err != nil {
			return Reply{}, err
		}
	}
	reply, result, err := s.result()
	if err != nil {
		return Reply{}, err
	}
	if result.Baseline != nil {
		return Reply{}, ErrProtocol
	}
	if cmd.Action == "finalize" && reply.Error == "" {
		return s.finalArtifacts(reply, result)
	}
	if result.Output != nil || result.Preview != nil {
		return Reply{}, ErrProtocol
	}
	return reply, nil
}

func (s *remoteSession) finalArtifacts(reply Reply, result *wire.Result) (Reply, error) {
	var err error
	if reply.Output, err = s.receiveArtifact("output.fig", result.Output, maxFIG); err != nil {
		return Reply{}, err
	}
	if reply.Preview, err = s.receiveArtifact("preview.png", result.Preview, maxImage); err != nil {
		return Reply{}, err
	}
	if _, err := s.stream.Recv(); err != io.EOF {
		if err == nil {
			return Reply{}, ErrProtocol
		}
		return Reply{}, streamError(err)
	}
	return reply, nil
}

func (s *remoteSession) result() (Reply, *wire.Result, error) {
	frame, err := s.stream.Recv()
	if err != nil {
		return Reply{}, nil, streamError(err)
	}
	result := frame.GetResult()
	if result == nil {
		return Reply{}, nil, ErrProtocol
	}
	reply, err := decodeResult(result)
	return reply, result, err
}

func (s *remoteSession) sendChunk(data []byte) error {
	return s.send(&wire.Request{Operation: &wire.Request_Chunk{Chunk: data}})
}

func (s *remoteSession) send(request *wire.Request) error {
	err := s.stream.Send(request)
	if err == io.EOF {
		// 若服务拒绝输入，读取状态以保留取消、超时和协议错误的区别。
		if _, err = s.stream.Recv(); err == nil {
			return ErrProtocol
		}
	}
	return streamError(err)
}

func (s *remoteSession) receiveArtifact(name string, blob *wire.Blob, limit int64) (Artifact, error) {
	err := receiveBlob(filepath.Join(s.output, name), blob, limit, func() ([]byte, error) {
		frame, err := s.stream.Recv()
		if err != nil {
			return nil, streamError(err)
		}
		return frame.GetChunk(), nil
	})
	if err != nil {
		return Artifact{}, err
	}
	return Artifact{Path: name, SHA256: blob.Sha256, Size: blob.Size}, nil
}

func (s *remoteSession) Close() { s.cancel() }

func streamError(err error) error {
	switch status.Code(err) {
	case codes.OK:
		return nil
	case codes.Canceled:
		return context.Canceled
	case codes.DeadlineExceeded:
		return context.DeadlineExceeded
	case codes.InvalidArgument, codes.FailedPrecondition, codes.DataLoss:
		return ErrProtocol
	default:
		return ErrUnavailable
	}
}
