//go:build gofig_native && cgo

// Command gofig-canvas runs the native, headless Go canvas over mutual TLS.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"google.golang.org/grpc"

	"github.com/godeps/gofig/canvas"
	"github.com/godeps/gofig/render"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "gofig-canvas:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	flags := flag.NewFlagSet("gofig-canvas", flag.ContinueOnError)
	addr := flags.String("addr", "127.0.0.1:7443", "gRPC listen address")
	fonts := flags.String("native-fonts", "", "font manifest for the native renderer")
	fallback := flags.String("fallback-worker", "", "optional executable for documents unsupported by the native engine")
	tmp := flags.String("temp-dir", os.TempDir(), "base directory for temporary canvas data")
	concurrency := flags.Int("max-concurrent", 1, "maximum number of open canvas sessions")
	drain := flags.Duration("drain-timeout", 25*time.Second, "maximum wait for admitted sessions during shutdown")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || *fonts == "" {
		return errors.New("usage: gofig-canvas --native-fonts /absolute/path/fonts.json [--addr host:port]")
	}
	if *drain <= 0 || *drain > 30*time.Minute {
		return errors.New("drain-timeout must be positive and at most 30m")
	}
	paths, preferred, err := render.LoadFontManifest(*fonts, "Alibaba PuHuiTi 3.0")
	if err != nil {
		return err
	}
	renderer, err := render.NewRenderer(paths)
	if err != nil {
		return err
	}
	defer renderer.Close()
	tls := canvas.TLSFiles{CA: os.Getenv("GOFIG_CANVAS_TLS_CA"), Cert: os.Getenv("GOFIG_CANVAS_TLS_CERT"), Key: os.Getenv("GOFIG_CANVAS_TLS_KEY")}
	service, err := canvas.NewNativeServer(canvas.Native{Renderer: renderer, Font: preferred, Fallback: canvas.Local{Executable: *fallback}}, *tmp, *concurrency, tls)
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	defer listener.Close()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	stopped := make(chan struct{})
	stopServing := context.AfterFunc(ctx, func() {
		timer := time.AfterFunc(*drain, service.Stop)
		service.GracefulStop()
		timer.Stop()
		close(stopped)
	})
	fmt.Fprintln(os.Stderr, "gofig-canvas listening on", listener.Addr())
	err = service.Serve(listener)
	if !stopServing() {
		<-stopped
	}
	if err != nil && !errors.Is(err, grpc.ErrServerStopped) {
		return err
	}
	return nil
}
