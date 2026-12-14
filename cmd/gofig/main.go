package main

import (
	"context"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"

	"github.com/godeps/gofig"
	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/render/fontfallback"
)

const usage = "用法: gofig inspect|compose|rename|set-text|resize|fonts|version|capabilities|create|query|lookup|tree|apply|validate|prepare|analyze|render|merge|diff|import|export|pack|unpack|recover|tools|schema [参数]"

func main() {
	ctx := context.Background()
	// Metadata commands finish synchronously and do not need a signal
	// goroutine or platform signal registration.
	if len(os.Args) < 2 || !metadataCommand(os.Args[1]) {
		signalCtx, cancel := signal.NotifyContext(ctx, os.Interrupt)
		defer cancel()
		ctx = signalCtx
	}
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(commandExitCode(err))
	}
}

func metadataCommand(name string) bool {
	switch name {
	case "-h", "--help", "version", "capabilities", "schema", "tools":
		return true
	}
	return false
}

func run(ctx context.Context, arguments []string, stdout, stderr io.Writer) error {
	if len(arguments) == 0 {
		return errors.New(usage)
	}
	command := arguments[0]
	switch command {
	case "version", "capabilities", "tools", "schema", "create", "query", "lookup", "tree", "apply", "validate", "prepare", "analyze", "render", "merge", "diff", "import", "export", "pack", "unpack", "recover":
		return agentCommand(ctx, command, arguments[1:], stdout, stderr)
	case "compose":
		return compose(ctx, arguments[1:], stderr)
	case "fonts":
		return fontsCommand(arguments[1:], stdout, stderr)
	case "inspect", "rename", "set-text", "resize":
		return edit(ctx, command, arguments[1:], stdout, stderr)
	case "-h", "--help":
		_, err := fmt.Fprintln(stdout, usage)
		return err
	default:
		return fmt.Errorf("未知的 FIG 命令 %q", command)
	}
}

func commandFlags(name string, stderr io.Writer) *flag.FlagSet {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(stderr)
	return flags
}

func parseFlags(flags *flag.FlagSet, arguments []string) error {
	if err := flags.Parse(arguments); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("%s 接收具名参数", flags.Name())
	}
	return nil
}

func edit(ctx context.Context, command string, args []string, stdout, stderr io.Writer) error {
	flags := commandFlags(command, stderr)
	input := flags.String("input", "", "源 FIG")
	var output, target, replacement *string
	var width, height *float64
	var suppliedWidth, suppliedHeight bool
	if command != "inspect" {
		output = flags.String("output", "", "新 FIG")
		target = flags.String("id", "", "图层 ID")
	}
	switch command {
	case "rename":
		replacement = flags.String("name", "", "新图层名称")
	case "set-text":
		replacement = flags.String("text", "", "新文字")
	case "resize":
		width = flags.Float64("width", 0, "新图层宽度")
		height = flags.Float64("height", 0, "新图层高度")
	}
	if err := parseFlags(flags, args); err != nil {
		return err
	}
	if *input == "" || (output != nil && *output == "") {
		return errors.New("请指定源 FIG 和适用的输出路径")
	}
	if replacement != nil {
		given := false
		flags.Visit(func(param *flag.Flag) {
			given = given || param.Name == "name" || param.Name == "text"
		})
		if !given {
			return errors.New("请指定新名称或文字")
		}
	}
	if command == "resize" {
		flags.Visit(func(param *flag.Flag) {
			suppliedWidth = suppliedWidth || param.Name == "width"
			suppliedHeight = suppliedHeight || param.Name == "height"
		})
		if !suppliedWidth && !suppliedHeight || *width < 0 || *height < 0 {
			return errors.New("请至少指定一个非负尺寸")
		}
	}
	if command == "inspect" && nativePath(*input) {
		return queryNative(ctx, command, *input, "", "", "", 100, 0, 8, false, stdout)
	}
	if command != "inspect" && (nativePath(*input) || nativePath(*output)) {
		return errors.New("use gofig apply for native edits")
	}
	file, err := os.Open(*input)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("源 FIG 须是普通文件")
	}
	if command == "inspect" {
		a, e := codec.OpenArchive(file, info.Size())
		if e != nil {
			return e
		}
		pages, e := codec.InspectPages(ctx, a)
		if e != nil {
			return e
		}
		return writeJSON(stdout, map[string]any{"pages": pages})
	}
	doc, err := fig.Open(ctx, file, info.Size())
	if err != nil {
		return err
	}
	id, err := fig.ParseID(*target)
	if err != nil {
		return err
	}
	switch command {
	case "rename":
		err = doc.Rename(ctx, id, *replacement)
	case "set-text":
		err = doc.SetText(ctx, id, *replacement)
	case "resize":
		switch {
		case suppliedWidth && suppliedHeight:
			err = doc.Resize(ctx, id, float32(*width), float32(*height))
		case suppliedWidth:
			err = doc.ResizeAxis(ctx, id, "width", float32(*width))
		default:
			err = doc.ResizeAxis(ctx, id, "height", float32(*height))
		}
	}
	if err != nil {
		return err
	}
	return writeDocument(ctx, doc, *output)
}

func inspect(doc *fig.Document, stdout io.Writer) error {
	type page struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		Internal bool   `json:"internalOnly"`
		Layers   int    `json:"childCount"`
	}
	result := make([]page, 0)
	for _, id := range doc.Pages() {
		layer, _ := doc.Layer(id)
		result = append(result, page{ID: id.String(), Name: layer.Name, Internal: layer.Internal, Layers: len(layer.Children)})
	}
	if err := json.MarshalWrite(stdout, struct {
		Pages []page `json:"pages"`
	}{Pages: result}); err != nil {
		return err
	}
	_, err := fmt.Fprintln(stdout)
	return err
}

func compose(ctx context.Context, args []string, stderr io.Writer) error {
	flags := commandFlags("compose", stderr)
	image := flags.String("image", "", "背景图片")
	title := flags.String("title", "", "独立文字层")
	font := flags.String("font", "", "文字字体（默认：已安装的普惠体或 Noto Sans SC）")
	width := flags.Int("width", 1080, "画布宽度")
	height := flags.Int("height", 1080, "画布高度")
	output := flags.String("output", "", "新 FIG")
	if err := parseFlags(flags, args); err != nil {
		return err
	}
	if *image == "" || *title == "" || *output == "" || *width < 32 || *height < 32 || *width > 4096 || *height > 4096 {
		return errors.New("请指定图片、标题、输出路径和有效画布尺寸")
	}
	if *font == "" {
		*font = defaultComposeFont()
	}
	file, err := os.Open(*image)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > 64<<20 {
		return errors.New("背景图片须是最多 64 MiB 的普通文件")
	}
	bitmap, err := io.ReadAll(io.LimitReader(file, 64<<20+1))
	if err != nil {
		return err
	}
	if len(bitmap) == 0 {
		return errors.New("背景图片为空")
	}
	doc, err := fig.New(ctx, "海报")
	if err != nil {
		return err
	}
	page := doc.Pages()[0]
	w, h := float32(*width), float32(*height)
	if _, err := doc.AddLayer(ctx, fig.LayerSpec{
		Parent: page, Kind: "RECTANGLE", Name: "背景",
		Bounds: fig.Bounds{Width: w, Height: h}, Image: bitmap,
	}); err != nil {
		return err
	}
	if _, err := doc.AddLayer(ctx, fig.LayerSpec{
		Parent: page, Kind: "TEXT", Name: "标题",
		Bounds: fig.Bounds{X: w * .06, Y: h * .08, Width: w * .88, Height: h * .7},
		Text:   *title, FontFamily: *font, FontStyle: "Bold", FontSize: max(8, w*.065),
		Solid: &fig.Color{R: 1, G: 1, B: 1, A: 1},
	}); err != nil {
		return err
	}
	return writeDocument(ctx, doc, *output)
}

func writeDocument(ctx context.Context, doc *fig.Document, destination string) error {
	temp, err := os.CreateTemp(filepath.Dir(destination), ".peek-fig-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	defer temp.Close()
	if err := doc.Write(ctx, temp); err != nil {
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Link(temp.Name(), destination)
}

// Default new designs to the installed Alibaba PuHuiTi 3.0 family, while
// leaving existing FIG files untouched and preserving Noto as a safe fallback
// for installations that have not provisioned the official font files.
func defaultComposeFont() string {
	return fontfallback.DefaultFamily()
}

// Structured errors retain stable exit categories; legacy commands still
// use exit status 1 for errors outside the Agent protocol.
func commandExitCode(err error) int {
	var e *agentError
	if !errors.As(err, &e) {
		return 1
	}
	switch e.Code {
	case "invalid_arguments":
		return 2
	case "unsupported", "compatibility_failed", "conversion_failed":
		return 3
	case "revision_conflict", "merge_conflict", "output_exists":
		return 4
	case "resource_limit":
		return 5
	case "cancelled":
		return 130
	default:
		return 1
	}
}
