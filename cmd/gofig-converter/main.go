package main

import (
	"context"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"

	"github.com/godeps/gofig/bundle"
	figprepare "github.com/godeps/gofig/prepare"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	if err := convert(ctx, os.Args[1:]); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, err)
		if errors.Is(err, figprepare.ErrLargeScene) {
			os.Exit(bundle.ConverterLargeSceneExitCode)
		}
		if errors.Is(err, figprepare.ErrUnsupported) {
			os.Exit(bundle.ConverterUnsupportedExitCode)
		}
		os.Exit(1)
	}
}

func convert(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("gofig-converter", flag.ContinueOnError)
	large := flags.Bool("large", false, "使用独立的大稿队列准备包协议")
	compact := flags.Bool("compact", false, "在普通队列预算内仅发布当前页使用的跨页变体")
	input := flags.String("input", "", "源 FIG 的绝对路径")
	output := flags.String("output", "", "准备包目录的绝对路径")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || *input == "" || *output == "" {
		return errors.New("请通过 --input 和 --output 指定 FIG 与空输出目录")
	}
	prepare := figprepare.Prepare
	if *compact && *large {
		return errors.New("--large 与 --compact 互斥")
	}
	if *compact {
		prepare = figprepare.PrepareCompact
	}
	if *large {
		prepare = figprepare.PrepareLarge
	}
	manifest, err := prepare(ctx, *input, *output)
	if err != nil {
		return err
	}
	summary := struct {
		Schema  string `json:"schema"`
		Pages   int    `json:"pages"`
		Objects int    `json:"objects"`
	}{manifest.Schema, len(manifest.Pages), len(manifest.Objects)}
	if err := json.MarshalWrite(os.Stdout, summary); err != nil {
		return err
	}
	_, err = fmt.Fprintln(os.Stdout)
	return err
}
