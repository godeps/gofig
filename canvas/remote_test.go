package canvas

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/json/jsontext"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"

	"github.com/godeps/gofig/canvas/wire"
)

type recordingCanvas struct {
	opened chan Spec
	closed chan struct{}
}

var fixtureFIG = bytes.Repeat([]byte("peek"), (5<<20)/4+1)

func (p recordingCanvas) Open(_ context.Context, spec Spec) (Session, Reply, error) {
	p.opened <- spec
	setup := Reply{Instructions: "Edit the selected design.",
		Tools: []Tool{{Name: "set_text", Description: "Update text", Parameters: map[string]any{"type": "object"}}}}
	if spec.InputPath == "" {
		baseline, err := writeCanvasFixture(spec.OutputDir, "baseline.fig", fixtureFIG)
		if err != nil {
			return nil, Reply{}, err
		}
		setup.Baseline = &baseline
	}
	return canvasFixture{output: spec.OutputDir, closed: p.closed}, setup, nil
}

type canvasFixture struct {
	output string
	closed chan struct{}
}

func (f canvasFixture) Do(command Command) (Reply, error) {
	switch command.Action {
	case "tool":
		return Reply{Text: command.Name + " " + string(command.Args)}, nil
	case "asset":
		data, err := os.ReadFile(command.Reference.Path)
		return Reply{Text: string(data)}, err
	case "preview":
		return Reply{Text: command.ExpectedText, Image: &Image{MIME: "image/png", Base64: "iVBORw0KGgo="},
			Revision: 1, TextLayoutChecked: true}, nil
	case "finalize":
		output, err := writeCanvasFixture(f.output, "output.fig", fixtureFIG)
		if err != nil {
			return Reply{}, err
		}
		preview, err := writeCanvasFixture(f.output, "preview.png", []byte("preview"))
		return Reply{Output: output, Preview: preview, DesignName: "海报"}, err
	}
	return Reply{}, ErrProtocol
}

func (f canvasFixture) Close() { f.closed <- struct{}{} }

func writeCanvasFixture(dir, name string, data []byte) (Artifact, error) {
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0600); err != nil {
		return Artifact{}, err
	}
	meta, err := describeBlob(path, "", maxFIG)
	if err != nil {
		return Artifact{}, err
	}
	return Artifact{Path: name, Size: meta.Size, SHA256: meta.Sha256}, nil
}

func TestRemoteCanvasTransfersSession(t *testing.T) {
	canvas := recordingCanvas{opened: make(chan Spec, 2), closed: make(chan struct{}, 2)}
	remote, serviceDir, _, _ := startCanvasFixture(t, canvas, 1)
	schedulerDir := t.TempDir()
	refData := []byte("initial image")
	ref := canvasInput(t, schedulerDir, "original.png", refData)
	source := canvasInput(t, schedulerDir, "local.fig", fixtureFIG)
	out := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	session, setup, err := remote.Open(ctx, Spec{RunID: "edit", InputPath: source.Path, References: []Reference{ref},
		SelectionIDs: []string{"10:1"}, OutputDir: out, Skills: packedSkillFixture, MaxSteps: 10})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if setup.Baseline != nil || len(setup.Tools) != 1 || setup.Tools[0].Parameters["type"] != "object" {
		t.Fatalf("invalid setup: %+v", setup)
	}
	opened := <-canvas.opened
	if !strings.HasPrefix(opened.InputPath, serviceDir+string(os.PathSeparator)) || opened.References[0].Name != ref.Name ||
		!opened.References[0].Required || len(opened.SelectionIDs) != 1 || opened.SelectionIDs[0] != "10:1" ||
		!reflect.DeepEqual(opened.Skills, packedSkillFixture) {
		t.Fatalf("incorrect remote paths or selection: %+v", opened)
	}
	assertCanvasFile(t, opened.InputPath, fixtureFIG)
	assertCanvasFile(t, opened.References[0].Path, refData)
	generated := canvasInput(t, schedulerDir, "generated.png", []byte("generated image"))
	reply, err := session.Do(Command{Action: "asset", Reference: &generated})
	if err != nil || reply.Text != "generated image" {
		t.Fatalf("add reference: %v %+v", err, reply)
	}
	reply, err = session.Do(Command{Action: "tool", Name: "set_text", Args: jsontext.Value(`{"text":"跨机器"}`)})
	if err != nil || reply.Text != `set_text {"text":"跨机器"}` {
		t.Fatalf("tool: %v %+v", err, reply)
	}
	reply, err = session.Do(Command{Action: "preview", ExpectedText: "跨机器"})
	if err != nil || reply.Revision != 1 || !reply.TextLayoutChecked || reply.Text != "跨机器" ||
		reply.Image == nil || reply.Image.Base64 != "iVBORw0KGgo=" {
		t.Fatalf("preview: %v %+v", err, reply)
	}
	reply, err = session.Do(Command{Action: "finalize"})
	if err != nil || reply.DesignName != "海报" || reply.Output.Size != int64(len(fixtureFIG)) {
		t.Fatalf("finish: %v %+v", err, reply)
	}
	assertCanvasFile(t, filepath.Join(out, reply.Output.Path), fixtureFIG)
	assertCanvasFile(t, filepath.Join(out, reply.Preview.Path), []byte("preview"))
	assertCanvasIdle(t, serviceDir)

	fresh := t.TempDir()
	freshSession, setup, err := remote.Open(ctx, Spec{RunID: "new", OutputDir: fresh, MaxSteps: 10})
	if err != nil {
		t.Fatal(err)
	}
	defer freshSession.Close()
	if setup.Baseline == nil {
		t.Fatal("missing baseline from a new canvas")
	}
	assertCanvasFile(t, filepath.Join(fresh, setup.Baseline.Path), fixtureFIG)
	freshSession.Close()
	assertCanvasIdle(t, serviceDir)
}

func TestRemoteCanvasRejectsInvalidAssetAndReleasesCapacity(t *testing.T) {
	canvas := recordingCanvas{opened: make(chan Spec, 2), closed: make(chan struct{}, 2)}
	remote, serviceDir, _, _ := startCanvasFixture(t, canvas, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if _, _, err := remote.Open(ctx, Spec{RunID: "bad_skill", OutputDir: t.TempDir(), MaxSteps: 10,
		Skills: []Skill{{Name: "invalid-skill", Instructions: strings.Repeat("x", 32_001)}}}); !errors.Is(err, ErrProtocol) {
		t.Fatalf("invalid local skill accepted: %v", err)
	}
	if len(canvas.opened) != 0 {
		t.Fatal("canvas received invalid local skill")
	}
	invalidSkills, err := remote.client.Edit(ctx)
	if err != nil {
		t.Fatal(err)
	}
	badStart := &wire.Start{Version: 1, RunId: "bad_wire_skill", MaxSteps: 10,
		Skills: []*wire.Skill{{Name: "", Instructions: "instructions"}}}
	if err := invalidSkills.Send(&wire.Request{Operation: &wire.Request_Start{Start: badStart}}); err != nil {
		t.Fatal(err)
	}
	if _, err := invalidSkills.Recv(); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("invalid wire skill accepted: %v", err)
	}
	assertCanvasIdle(t, serviceDir)
	upload, err := remote.client.Edit(ctx)
	if err != nil {
		t.Fatal(err)
	}
	input := &wire.Start{Version: 1, RunId: "bad_asset", MaxSteps: 10,
		InputFig: &wire.Blob{Size: 3, Sha256: strings.Repeat("0", 64)}}
	if err := upload.Send(&wire.Request{Operation: &wire.Request_Start{Start: input}}); err != nil {
		t.Fatal(err)
	}
	frame, err := upload.Recv()
	if err != nil || frame.GetAccepted() == nil {
		t.Fatalf("upload not accepted: %v", err)
	}
	if err := upload.Send(&wire.Request{Operation: &wire.Request_Chunk{Chunk: []byte("bad")}}); err != nil {
		t.Fatal(err)
	}
	if _, err := upload.Recv(); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("corrupt asset accepted: %v", err)
	}
	if len(canvas.opened) != 0 {
		t.Fatal("canvas received corrupt input")
	}
	assertCanvasIdle(t, serviceDir)

	session, _, err := remote.Open(ctx, Spec{RunID: "first", OutputDir: t.TempDir(), MaxSteps: 10})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if _, _, err := remote.Open(ctx, Spec{RunID: "busy", OutputDir: t.TempDir(), MaxSteps: 10}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("capacity limit not enforced: %v", err)
	}
	session.Close()
	assertCanvasIdle(t, serviceDir)
	session, _, err = remote.Open(ctx, Spec{RunID: "after_cancel", OutputDir: t.TempDir(), MaxSteps: 10})
	if err != nil {
		t.Fatal(err)
	}
	session.Close()
	assertCanvasIdle(t, serviceDir)
}

func TestCanvasTLSRequiresSchedulerCertificate(t *testing.T) {
	canvas := recordingCanvas{opened: make(chan Spec, 1), closed: make(chan struct{}, 1)}
	_, _, target, files := startCanvasFixture(t, canvas, 1)
	// 缺少客户端证书时，gRPC 不得建立应用会话。
	tls, err := files.config(false)
	if err != nil {
		t.Fatal(err)
	}
	tls.Certificates = nil
	conn, err := grpc.NewClient(target, grpc.WithTransportCredentials(credentials.NewTLS(tls)))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	stream, err := wire.NewCanvasClient(conn).Edit(ctx)
	if err == nil {
		_, err = stream.Recv()
	}
	if status.Code(err) != codes.Unavailable || len(canvas.opened) != 0 {
		t.Fatalf("unexpected result with no scheduler certificate: %v", err)
	}
}

func assertCanvasFile(t *testing.T, path string, expected []byte) {
	t.Helper()
	actual, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(actual, expected) {
		t.Fatalf("%s: got %d bytes, want %d: %v", path, len(actual), len(expected), err)
	}
}

func canvasInput(t *testing.T, dir, name string, data []byte) Reference {
	t.Helper()
	artifact, err := writeCanvasFixture(dir, name, data)
	if err != nil {
		t.Fatal(err)
	}
	return Reference{Path: filepath.Join(dir, name), Name: name, SHA256: artifact.SHA256, Required: true}
}

func assertCanvasIdle(t *testing.T, dir string) {
	t.Helper()
	for i := 0; i < 150; i++ {
		files, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(files) == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("canvas workspace still active")
}

func startCanvasFixture(t *testing.T, backend Backend, slots int) (*Remote, string, string, TLSFiles) {
	t.Helper()
	clientTLS, serverTLS := canvasCertificates(t)
	dir := t.TempDir()
	server, err := newServer(backend, dir, slots, serverTLS)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	remote, err := NewRemote(listener.Addr().String(), clientTLS)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = remote.Close() })
	return remote, dir, listener.Addr().String(), clientTLS
}

func canvasCertificates(t *testing.T) (TLSFiles, TLSFiles) {
	t.Helper()
	dir := t.TempDir()
	now := time.Now()
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	caPublic, caKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, caPublic, caKey)
	if err != nil {
		t.Fatal(err)
	}
	writePEM := func(name, kind string, data []byte) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: data}), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	root := writePEM("ca.pem", "CERTIFICATE", caDER)
	issue := func(usage x509.ExtKeyUsage, name string) TLSFiles {
		public, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		leaf := &x509.Certificate{SerialNumber: big.NewInt(int64(usage) + 1), NotBefore: ca.NotBefore, NotAfter: ca.NotAfter,
			KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{usage}, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}}
		cert, err := x509.CreateCertificate(rand.Reader, leaf, ca, public, caKey)
		if err != nil {
			t.Fatal(err)
		}
		private, err := x509.MarshalPKCS8PrivateKey(key)
		if err != nil {
			t.Fatal(err)
		}
		return TLSFiles{CA: root, Cert: writePEM(name+".pem", "CERTIFICATE", cert), Key: writePEM(name+".key", "PRIVATE KEY", private)}
	}
	return issue(x509.ExtKeyUsageClientAuth, "client"), issue(x509.ExtKeyUsageServerAuth, "server")
}
