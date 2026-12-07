//go:build gofig_native && cgo

package canvas

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

func TestNativeOccurrenceMarkdownReflowsNestedFrame(t *testing.T) {
	renderer := instanceStructureRenderer(t)
	for _, tc := range []struct {
		name   string
		locked bool
	}{
		{name: "仅重排选中的放置"},
		{name: "无法移动锁定的后续图层时回滚", locked: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seed := inlineTestSession(t)
			master := mutationLayer(t, seed, seed.page, "FRAME", "Master", figcodec.Bounds{Width: 200, Height: 260})
			flow := mutationLayer(t, seed, master, "FRAME", "Flow", figcodec.Bounds{Width: 180, Height: 240})
			label, err := seed.doc.AddLayer(seed.ctx, figcodec.LayerSpec{
				Parent: flow, Kind: "TEXT", Name: "Rich", Text: "Some original", TextAutoResize: "HEIGHT",
				Bounds: figcodec.Bounds{Width: 85, Height: 34}, FontFamily: "Inter", FontStyle: "Regular", FontSize: 14,
			})
			if err != nil {
				t.Fatal(err)
			}
			shape, err := seed.doc.AddLayer(seed.ctx, figcodec.LayerSpec{
				Parent: flow, Kind: "RECTANGLE", Name: "Untouched", Bounds: figcodec.Bounds{Y: 39, Width: 18, Height: 12},
				Visual: figcodec.LayerVisual{Locked: tc.locked},
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := seed.doc.SetStackLayout(seed.ctx, flow, figcodec.StackLayout{
				Direction: "VERTICAL", PrimarySize: "FIXED", CounterSize: "FIXED", Gap: 5,
			}); err != nil {
				t.Fatal(err)
			}
			if err := seed.doc.DeclareDesignContainer(seed.ctx, master, "SYMBOL", nil, true); err != nil {
				t.Fatal(err)
			}
			place := func(name string, x float32) figcodec.ID {
				t.Helper()
				id := mutationLayer(t, seed, seed.page, "FRAME", name, figcodec.Bounds{X: x, Width: 200, Height: 260})
				if err := seed.doc.DeclareDesignContainer(seed.ctx, id, "INSTANCE", &master, false); err != nil {
					t.Fatal(err)
				}
				return id
			}
			owner, sibling := place("Current", 230), place("Sibling", 460)
			labelPath, shapePath := owner.String()+"/"+label.String(), owner.String()+"/"+shape.String()
			if !tc.locked {
				if err := seed.doc.SetOccurrenceContent(seed.ctx, shapePath, figcodec.OccurrenceContentChange{Name: new("Untouched override")}); err != nil {
					t.Fatal(err)
				}
			}
			file := filepath.Join(t.TempDir(), "source.fig")
			if err := os.WriteFile(file, writeMutationFIG(t, seed), 0600); err != nil {
				t.Fatal(err)
			}
			s := openInstanceStructure(t, renderer, file, owner.String())
			controls := []figcodec.ID{master, flow, label, shape, sibling}
			original := instanceStructureRecords(t, s.doc, controls...)
			edit := func(path string) string {
				return fmt.Sprintf(`{"id":%q,"markdown":true,"text":%q}`, path, "# Head\n\n- A **long** item that wraps under the limited width")
			}
			rejectMutation(t, s, "set_text", edit(sibling.String()+"/"+label.String()))
			if tc.locked {
				rejectMutation(t, s, "set_text", edit(labelPath))
				return
			}
			getNode := func(s *nativeSession, path string) map[string]any {
				t.Helper()
				return runMutation(t, s, "get_node", fmt.Sprintf(`{"id":%q}`, path))
			}
			if before := getNode(s, shapePath); before["y"] != float64(39) {
				t.Fatalf("重排前的矩形位置不符: %+v", before)
			}
			result := runMutation(t, s, "set_text", edit(labelPath))
			if result["text"] != "Head\nA long item that wraps under the limited width" || s.revision != 1 {
				t.Fatalf("文字或修订号不符: %+v / %d", result, s.revision)
			}
			text := getNode(s, labelPath)
			box := getNode(s, shapePath)
			if text["width"] != float64(85) || text["height"].(float64) <= 34 ||
				box["y"] != text["height"].(float64)+5 || box["name"] != "Untouched override" {
				t.Fatalf("重排后文字或矩形不符: %+v / %+v", text, box)
			}
			reopened := reopenInstanceStructure(t, s, renderer, owner.String())
			if !reflect.DeepEqual(text, getNode(reopened, labelPath)) || !reflect.DeepEqual(box, getNode(reopened, shapePath)) ||
				!reflect.DeepEqual(original, instanceStructureRecords(t, reopened.doc, controls...)) ||
				!reflect.DeepEqual(instanceStructureSelection(t, s, owner.String()), instanceStructureSelection(t, reopened, owner.String())) {
				t.Fatal("保存重开后重排几何、对照记录或选区不一致")
			}
		})
	}
}

func TestNativeOccurrenceMarkdownInheritsSingleLineTruncation(t *testing.T) {
	renderer := instanceStructureRenderer(t)
	seed := inlineTestSession(t)
	master := mutationLayer(t, seed, seed.page, "FRAME", "Master", figcodec.Bounds{Width: 200, Height: 260})
	label, err := seed.doc.AddLayer(seed.ctx, figcodec.LayerSpec{
		Parent: master, Kind: "TEXT", Name: "Rich", Text: "Some original",
		Bounds: figcodec.Bounds{Width: 100, Height: 45}, FontFamily: "Inter", FontStyle: "Regular", FontSize: 14,
		Typography: figcodec.LayerTypography{Format: figcodec.TextFormat{Truncate: true, MaxLines: 1}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := seed.doc.DeclareDesignContainer(seed.ctx, master, "SYMBOL", nil, true); err != nil {
		t.Fatal(err)
	}
	owner := mutationLayer(t, seed, seed.page, "FRAME", "Current", figcodec.Bounds{X: 230, Width: 200, Height: 260})
	if err := seed.doc.DeclareDesignContainer(seed.ctx, owner, "INSTANCE", &master, false); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "source.fig")
	if err := os.WriteFile(file, writeMutationFIG(t, seed), 0600); err != nil {
		t.Fatal(err)
	}
	s := openInstanceStructure(t, renderer, file, owner.String())
	path := owner.String() + "/" + label.String()
	args := func(markdown string) string {
		return fmt.Sprintf(`{"id":%q,"markdown":true,"text":%q}`, path, markdown)
	}
	rejectMutation(t, s, "set_text", args("# Head"))
	const text = "Head\nA long item that wraps under the limited width"
	if got := runMutation(t, s, "set_text", args("# Head\n\n- A **long** item that wraps under the limited width")); got["text"] != text {
		t.Fatalf("文字未完整保存: %+v", got)
	}
	check := func(s *nativeSession) string {
		t.Helper()
		id := fmt.Sprintf(`{"id":%q}`, path)
		node := runMutation(t, s, "get_node", id)
		jsx := runMutation(t, s, "get_jsx", id)["jsx"].(string)
		if node["width"] != float64(100) || node["height"] != float64(45) || node["characters"] != text ||
			!strings.Contains(jsx, `maxLines={1}`) || !strings.Contains(jsx, `list="unordered"`) || !strings.Contains(jsx, "under the limited width") {
			t.Fatalf("名义几何或 JSX 语义不符: %+v / %s", node, jsx)
		}
		reply := nativeCall(t, s, Command{Action: "tool", Name: "export_image", Args: jsontext.Value(fmt.Sprintf(`{"ids":[%q],"scale":1}`, path))})
		image := decodeOccurrenceExport(t, reply, "PNG")
		if bounds := image.Bounds(); bounds.Dx() != 100 || bounds.Dy() != 53 {
			t.Fatalf("单行导出的尺寸不符: %v", bounds)
		}
		return reply.Image.Base64
	}
	image := check(s)
	reopened := reopenInstanceStructure(t, s, renderer, owner.String())
	if check(reopened) != image {
		t.Fatal("重开后单行导出的像素变化")
	}
}

func TestNativeOccurrenceMarkdownFormalRoundTrip(t *testing.T) {
	fixture, font := os.Getenv("PEEK_FIG_OCCURRENCE_MARKDOWN"), os.Getenv("PEEK_FIG_OCCURRENCE_MARKDOWN_FONT")
	if fixture == "" || font == "" {
		t.Skip("设置实例 Markdown 正式原稿和 Inter 字体以验证原生绘制")
	}
	renderer, err := figrender.NewRenderer(filepath.SplitList(font))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(renderer.Close)
	backend := Native{Renderer: renderer, Font: "Inter"}
	artifacts := t.ArtifactDir()
	const owner = "63452394:12"
	const path = owner + "/63452394:6"
	const siblingPath = "63452394:21/63452394:6"
	open := func(input, stage string) *nativeSession {
		t.Helper()
		output := filepath.Join(artifacts, stage)
		if err := os.Mkdir(output, 0700); err != nil {
			t.Fatal(err)
		}
		session, _, err := backend.Open(t.Context(), Spec{
			RunID: "occurrence-markdown", OutputDir: output, InputPath: input,
			SelectionIDs: []string{owner}, MaxSteps: 20,
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(session.Close)
		return session.(*nativeSession)
	}
	read := func(s *nativeSession, name, args string) string {
		t.Helper()
		reply := nativeCall(t, s, Command{Action: "tool", Name: name, Args: jsontext.Value(args)})
		var payload map[string]any
		if err := json.Unmarshal([]byte(reply.Text), &payload); err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(payload, json.Deterministic(true))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	query := func(s *nativeSession, name, id string) string {
		t.Helper()
		return read(s, name, fmt.Sprintf(`{"id":%q}`, id))
	}
	edit := func(id, markdown string) Command {
		t.Helper()
		args, err := json.Marshal(map[string]any{"id": id, "text": markdown, "markdown": true})
		if err != nil {
			t.Fatal(err)
		}
		return Command{Action: "tool", Name: "set_text", Args: args}
	}
	save := func(s *nativeSession, name string) *nativeSession {
		t.Helper()
		before := nativeCall(t, s, Command{Action: "preview"})
		final := nativeCall(t, s, Command{Action: "finalize"})
		copyPath := filepath.Join(artifacts, name+".fig")
		raw, err := os.ReadFile(filepath.Join(s.spec.OutputDir, final.Output.Path))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(copyPath, raw, 0600); err != nil {
			t.Fatal(err)
		}
		result := open(copyPath, name)
		after := nativeCall(t, result, Command{Action: "preview"})
		if before.Image == nil || after.Image == nil || before.Image.Base64 != after.Image.Base64 {
			t.Fatal("保存重开后的预览与编辑即时预览不一致")
		}
		return result
	}
	s := open(fixture, "original")
	selection := read(s, "get_selection", `{"depth":0}`)
	initial := query(s, "get_node", path)
	master, sibling := query(s, "get_node", "63452394:3"), query(s, "get_node", "63452394:21")
	unchanged := make(map[string]map[string][32]byte)
	for _, id := range []string{"63452394:3", "63452394:6", "63452394:21"} {
		unchanged[id] = componentRecordFields(t, s.doc, id)
	}
	assertScope := func(s *nativeSession) {
		t.Helper()
		if query(s, "get_node", "63452394:3") != master || query(s, "get_node", "63452394:21") != sibling ||
			read(s, "get_selection", `{"depth":0}`) != selection {
			t.Fatal("选区、主组件或兄弟放置已变化")
		}
		for id, want := range unchanged {
			if !reflect.DeepEqual(componentRecordFields(t, s.doc, id), want) {
				t.Fatalf("源记录已变化: %s", id)
			}
		}
	}
	const markdown = "# Head\n\n- a **strong** item"
	for _, cmd := range []Command{edit(siblingPath, markdown), edit("63452394:6", markdown), edit(path, "\x00"), edit(owner+"/63452394:4", markdown)} {
		reply, err := s.Do(cmd)
		if err != nil || reply.Error == "" || s.revision != 0 || query(s, "get_node", path) != initial {
			t.Fatalf("无效请求改变了实例文字、范围或版本: %+v / %v", reply, err)
		}
	}
	reply := nativeCall(t, s, edit(path, markdown))
	if !strings.Contains(reply.Text, `"text":"Head\na strong item"`) {
		t.Fatalf("set_text 返回不符: %s", reply.Text)
	}
	node := query(s, "get_node", path)
	jsx := query(s, "get_jsx", path)
	for _, want := range []string{`"characters":"Head\na strong item"`, `"width":180`, `"height":19`, `"x":14`, `"y":44`} {
		if !strings.Contains(node, want) {
			t.Fatalf("get_node 缺少 %s: %s", want, node)
		}
	}
	for _, want := range []string{`size={40}`, `lineHeight=\"150%\"`, `list=\"unordered\"`, `weight={700}>{\"strong\"}</Span>`} {
		if !strings.Contains(jsx, want) {
			t.Fatalf("get_jsx 缺少 %s: %s", want, jsx)
		}
	}
	assertScope(s)
	reopened := save(s, "heading-list-strong")
	if query(reopened, "get_node", path) != node || query(reopened, "get_jsx", path) != jsx {
		t.Fatal("Go 重开后文字或 JSX 变化")
	}
	assertScope(reopened)
	assertOccurrenceMarkdownDrawing(t, reopened, renderer, artifacts)
	t.Logf("首次写入及 Go 重开: %s / %s", node, jsx)
	if invalid, err := reopened.Do(edit(path, "\x00")); err != nil || invalid.Error == "" || reopened.revision != 0 ||
		query(reopened, "get_jsx", path) != jsx {
		t.Fatalf("无效的后续请求破坏了原有富文本: %+v / %v", invalid, err)
	}

	nativeCall(t, reopened, edit(path, "Revised **🙂**"))
	reedited := save(reopened, "reedited")
	jsx = query(reedited, "get_jsx", path)
	if !strings.Contains(jsx, `weight={700}>{\"🙂\"}</Span>`) || strings.Contains(jsx, "unordered") || strings.Contains(jsx, "Head") {
		t.Fatalf("后续写入保留了旧 Markdown 或丢失代理对样式: %s", jsx)
	}
	assertScope(reedited)
	reply = nativeCall(t, reedited, edit(path, ""))
	if !strings.Contains(reply.Text, `"text":""`) {
		t.Fatalf("清空返回了旧内容: %s", reply.Text)
	}
	empty := save(reedited, "empty")
	if jsx := query(empty, "get_jsx", path); strings.Contains(jsx, "Revised") || strings.Contains(jsx, "Previous") || strings.Contains(jsx, "Inter occurrence") {
		t.Fatalf("清空后重开仍返回旧文字: %s", jsx)
	}
	assertScope(empty)
}

func assertOccurrenceMarkdownDrawing(t *testing.T, s *nativeSession, renderer *figrender.Renderer, artifacts string) {
	t.Helper()
	frame, _, err := s.buildFrame(1400)
	if err != nil {
		t.Fatal(err)
	}
	var heading, strong, marker bool
	for _, draw := range frame.Draws {
		if draw.Op != figrender.Text {
			continue
		}
		switch draw.Characters {
		case "Head":
			heading = len(draw.TextRuns) == 1 && draw.TextRuns[0].FontSize == 40 && draw.TextRuns[0].FontWeight == 700
		case "a strong item":
			strong = len(draw.TextRuns) == 3 && draw.TextRuns[1].End == 8 && draw.TextRuns[1].FontWeight == 700
		case "•":
			marker = draw.FontSize == 16
		}
	}
	if !heading || !strong || !marker {
		t.Fatalf("原生排版缺少标题、列表标记或字重区间: %t / %t / %t", heading, marker, strong)
	}
	frame.BackgroundARGB = 0xffffffff
	withMarker, err := renderer.ReviewPNG(t.Context(), frame)
	if err != nil {
		t.Fatal(err)
	}
	frame.Draws = slices.DeleteFunc(frame.Draws, func(draw figrender.Draw) bool { return draw.Characters == "•" })
	withoutMarker, err := renderer.ReviewPNG(t.Context(), frame)
	if err != nil || bytes.Equal(withMarker, withoutMarker) {
		t.Fatalf("列表标记没有实际进入 PNG: %v", err)
	}
	if err := os.WriteFile(filepath.Join(artifacts, "native-list-on-white.png"), withMarker, 0600); err != nil {
		t.Fatal(err)
	}
}
