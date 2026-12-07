//go:build gofig_native && cgo

package canvas

import (
	"bytes"
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"image"
	_ "image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	figrender "github.com/godeps/gofig/render"
	_ "golang.org/x/image/webp"
)

// 使用发布的旧画布作为独立基准，两种引擎都通过会话协议执行工具，并由同一读者重开最终文件。
func TestPublishedCanvasWorkerParity(t *testing.T) {
	bin := os.Getenv("GOFIG_TEST_TS_WORKER")
	if bin == "" {
		t.Skip("设置 GOFIG_TEST_TS_WORKER 和 GOFIG_TEST_FONT_MANIFEST 运行跨后端验收")
	}
	files, family, err := figrender.LoadFontManifest(os.Getenv("GOFIG_TEST_FONT_MANIFEST"), "Noto Sans SC")
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := figrender.NewRenderer(files)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(renderer.Close)
	reference := Local{Executable: bin}
	candidate := Native{Renderer: renderer, Font: family}
	open := func(t *testing.T, b Backend, input string) (Session, Reply, string) {
		t.Helper()
		dir := t.TempDir()
		session, setup, err := b.Open(t.Context(), Spec{RunID: "canvas-parity", InputPath: input, OutputDir: dir, MaxSteps: 50})
		if err != nil {
			t.Fatalf("打开 %T: %v", b, err)
		}
		t.Cleanup(session.Close)
		return session, setup, dir
	}
	_, tsTools, _ := open(t, reference, "")
	_, goTools, _ := open(t, candidate, "")
	t.Run("会话技能", func(t *testing.T) {
		// 两端都通过真正的双向 TLS 流打开会话，让选择的后端验证传输后的契约。
		const name = "紧凑布局"
		skills := []Skill{
			{Name: name, Description: "排版说明", Instructions: "正文使用 4px 网格。\n按顺序绘制图层。"},
			{Name: name, Description: "第二个同名技能", Instructions: "同名时不应返回第二项"},
		}
		var referenceTool Tool
		for index, backend := range []Backend{reference, candidate} {
			remote, _, _, _ := startCanvasFixture(t, backend, 2)
			openRemote := func(skills []Skill) (Session, Reply) {
				session, setup, err := remote.Open(t.Context(), Spec{
					RunID: "skills", OutputDir: t.TempDir(), MaxSteps: 4, Skills: skills,
				})
				if err != nil {
					t.Fatal(err)
				}
				return session, setup
			}
			empty, base := openRemote(nil)
			empty.Close()
			session, setup := openRemote(skills)
			t.Cleanup(session.Close)
			if len(setup.Tools) != len(base.Tools)+1 || setup.Tools[len(setup.Tools)-1].Name != "load_skill" {
				t.Fatalf("%T 未按会话切换技能工具", backend)
			}
			for _, tool := range base.Tools {
				if tool.Name == "load_skill" {
					t.Fatalf("%T 为无技能会话发布了 load_skill", backend)
				}
			}
			tool := setup.Tools[len(setup.Tools)-1]
			if index == 0 {
				referenceTool = tool
			} else if !reflect.DeepEqual(referenceTool, tool) {
				t.Fatalf("两端技能工具合同不同：%+v / %+v", referenceTool, tool)
			}
			for _, check := range []struct{ args, text, failure string }{
				{`{"name":"紧凑布局"}`, `{"name":"紧凑布局","instructions":"正文使用 4px 网格。\n按顺序绘制图层。"}`, ""},
				{`{"name":"missing"}`, `{"error":"Unknown skill. Use a name from the available skills list."}`, ""},
				{`{}`, "", "Invalid arguments for this document tool."},
				{`{"name":null}`, "", "Invalid arguments for this document tool."},
			} {
				got, err := session.Do(Command{Action: "tool", Name: "load_skill", Args: jsontext.Value(check.args)})
				if err != nil || got.Text != check.text || got.Error != check.failure {
					t.Fatalf("%T 技能调用 %s: %q / %q (%v)", backend, check.args, got.Text, got.Error, err)
				}
			}
			session.Close()
		}
	})
	t.Run("发布的参数", func(t *testing.T) {
		registry := map[string]Tool{}
		for _, tool := range goTools.Tools {
			registry[tool.Name] = tool
		}
		if len(tsTools.Tools) == 0 {
			t.Fatal("基准没有发布工具")
		}
		for _, tool := range tsTools.Tools {
			got, ok := registry[tool.Name]
			if !ok {
				t.Errorf("缺少工具 %s", tool.Name)
				continue
			}
			wantProps, _ := tool.Parameters["properties"].(map[string]any)
			props, _ := got.Parameters["properties"].(map[string]any)
			for key := range wantProps {
				if _, ok := props[key]; !ok {
					t.Errorf("%s 缺少参数 %s", tool.Name, key)
				}
			}
		}
	})
	t.Run("参考图", func(t *testing.T) {
		var original bytes.Buffer
		if err := png.Encode(&original, image.NewRGBA(image.Rect(0, 0, 1536, 768))); err != nil {
			t.Fatal(err)
		}
		asset := canvasInput(t, t.TempDir(), "layout-reference.png", original.Bytes())
		var want nativeAssetInfo
		for _, b := range []Backend{reference, candidate} {
			s, setup, err := b.Open(t.Context(), Spec{RunID: "references", OutputDir: t.TempDir(), MaxSteps: 4, References: []Reference{asset}})
			if err != nil {
				t.Fatalf("%T: %v", b, err)
			}
			t.Cleanup(s.Close)
			if setup.Baseline == nil || len(setup.Images) != 1 {
				t.Fatalf("%T 的初始素材不完整", b)
			}
			r, err := s.Do(Command{Action: "asset", Reference: &asset})
			if err != nil || r.Error != "" || r.Image == nil {
				t.Fatalf("%T 上传素材: %v %s", b, err, r.Error)
			}
			for _, img := range []Image{setup.Images[0], *r.Image} {
				raw, err := base64.StdEncoding.DecodeString(img.Base64)
				if err != nil {
					t.Fatal(err)
				}
				config, codec, err := image.DecodeConfig(bytes.NewReader(raw))
				if err != nil || img.MIME != "image/jpeg" || codec != "jpeg" || config.Width != 1024 || config.Height != 512 {
					t.Fatalf("%T 参考图 %s %dx%d %v", b, img.MIME, config.Width, config.Height, err)
				}
			}
			var info nativeAssetInfo
			if err := json.Unmarshal([]byte(r.Text), &info); err != nil {
				t.Fatal(err)
			}
			if info.ImageHash == "" || info.Width != 1536 || info.Height != 768 || !info.Required || info.Name != asset.Name {
				t.Fatalf("%T 的原始素材信息 %v", b, info)
			}
			if want.ImageHash != "" && want != info {
				t.Fatalf("参考图信息差异 TS %v Go %v", want, info)
			}
			want = info
		}
	})
	type object = map[string]any
	call := func(t *testing.T, s Session, name string, args object) (Reply, object) {
		t.Helper()
		data, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		reply, err := s.Do(Command{Action: "tool", Name: name, Args: jsontext.Value(data)})
		if err != nil || reply.Error != "" {
			t.Fatalf("%s: %v %s", name, err, reply.Error)
		}
		var result object
		if reply.Image == nil {
			if err := json.Unmarshal([]byte(reply.Text), &result); err != nil {
				t.Fatalf("%s 响应 %s: %v", name, reply.Text, err)
			}
			if result["error"] != nil {
				t.Fatalf("%s 返回 %v", name, result["error"])
			}
		}
		return reply, result
	}
	lookup := func(t *testing.T, s Session, name string) string {
		t.Helper()
		_, result := call(t, s, "find_nodes", object{"name": name})
		nodes, _ := result["nodes"].([]any)
		for _, raw := range nodes {
			n, _ := raw.(object)
			if n["name"] == name {
				id, _ := n["id"].(string)
				if id != "" {
					return id
				}
			}
		}
		t.Fatalf("找不到 %s: %v", name, result)
		return ""
	}
	type snapshot struct {
		state   object
		palette object
		calc    object
		size    map[string]image.Point
	}
	drive := func(t *testing.T, backend Backend) snapshot {
		t.Helper()
		s, _, dir := open(t, backend, "")
		call(t, s, "get_selection", object{"depth": 0})
		_, calc := call(t, s, "calc", object{"expr": `["-2**2","round(-1.5)","sqrt(16)","1/0"]`})
		call(t, s, "render", object{"jsx": `<Frame name="Parity Card" w={180} h={96} bg="#ffffff"><Rectangle name="Swatch" w={20} h={12} fill="#123456" /><Text name="Label" w={100} h={24} size={14}>Before</Text></Frame>`, "x": 12, "y": 8})
		root, swatch, label := lookup(t, s, "Parity Card"), lookup(t, s, "Swatch"), lookup(t, s, "Label")
		call(t, s, "get_jsx", object{"id": root, "path": ""})
		call(t, s, "update_node", object{"id": swatch, "name": "Color", "opacity": "0.75", "width": 24, "height": 16, "corner_radius": 2})
		call(t, s, "set_fill", object{"id": swatch, "color": "#123456", "color_end": "#345678", "gradient": "left-right"})
		call(t, s, "set_stroke", object{"id": swatch, "color": "#123456", "weight": "2", "align": "OUTSIDE"})
		call(t, s, "set_text", object{"id": label, "text": "After"})
		call(t, s, "set_text_properties", object{"id": label, "align_horizontal": "CENTER", "align_vertical": "CENTER", "auto_resize": "NONE", "direction": "LTR", "text_decoration": "NONE"})
		call(t, s, "set_layout", object{"id": root, "direction": "HORIZONTAL", "spacing": "8", "padding": 4, "align": "CENTER", "counter_align": "CENTER"})
		call(t, s, "set_layout_child", object{"id": swatch, "sizing_horizontal": "FIXED", "sizing_vertical": "FIXED", "grow": 0, "align_self": "CENTER"})
		call(t, s, "render", object{"parent_id": root, "insert_index": 0, "jsx": `<Frame name="Temporary" w={3} h={3} />`})
		temp := lookup(t, s, "Temporary")
		call(t, s, "render", object{"jsx": `<Ellipse name="Move me" w={8} h={8} />`})
		move := lookup(t, s, "Move me")
		call(t, s, "reparent_node", object{"id": move, "parent_id": temp})
		call(t, s, "delete_node", object{"id": temp})
		call(t, s, "replace_colors", object{"root_id": root, "mappings": []object{{"from": "#123456", "to": "#978645"}}})
		_, pal := call(t, s, "get_palette", object{"root_id": root})
		size := map[string]image.Point{}
		for _, format := range []string{"PNG", "JPG", "WEBP"} {
			reply, _ := call(t, s, "export_image", object{"ids": []string{root}, "format": format, "scale": "1.25", "maxEdge": 256.5})
			if reply.Image == nil {
				t.Fatalf("%s 没有图片", format)
			}
			data, err := base64.StdEncoding.DecodeString(reply.Image.Base64)
			if err != nil {
				t.Fatal(err)
			}
			config, _, err := image.DecodeConfig(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			size[format] = image.Pt(config.Width, config.Height)
		}
		review, err := s.Do(Command{Action: "preview"})
		if err != nil || review.Error != "" || review.Image == nil {
			t.Fatalf("审阅: %s %v", review.Error, err)
		}
		final, err := s.Do(Command{Action: "finalize"})
		if err != nil || final.Error != "" || final.Output.Path == "" {
			t.Fatalf("保存: %s %v", final.Error, err)
		}
		// 两份文件均用独立旧读者重开，避免新写入器与新读者同时遗漏一个字段。
		reader, _, _ := open(t, reference, filepath.Join(dir, final.Output.Path))
		_, state := call(t, reader, "get_node", object{"id": lookup(t, reader, "Parity Card"), "depth": 3})
		_, gone := call(t, reader, "find_nodes", object{"name": "Move me"})
		if gone["count"] != float64(0) {
			t.Fatalf("删除容器后仍有子层: %v", gone)
		}
		return snapshot{state, pal, calc, size}
	}
	var want, got snapshot
	ok := t.Run("TS", func(t *testing.T) { want = drive(t, reference) })
	ok = t.Run("Go", func(t *testing.T) { got = drive(t, candidate) }) && ok
	if !ok {
		return
	}
	for _, part := range []struct {
		name      string
		want, got any
	}{
		{"重开后的可编辑图层", want.state, got.state}, {"颜色与使用数量", want.palette, got.palette}, {"计算", want.calc, got.calc}, {"三种图片格式的尺寸", want.size, got.size},
	} {
		t.Run(part.name, func(t *testing.T) {
			a, b := parityValue(part.want), parityValue(part.got)
			if a != b {
				t.Errorf("TS %s\nGo %s", a, b)
			}
		})
	}
}

// 工具创建的 ID 由各文档独立分配，比较属性、树次序和颜色条目时保留其余字段。
func parityValue(v any) string {
	var scrub func(any)
	scrub = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, y := range x {
				if k == "id" || k == "rootId" {
					delete(x, k)
					continue
				}
				scrub(y)
			}
		case []any:
			for _, y := range x {
				scrub(y)
			}
		}
	}
	scrub(v)
	b, _ := json.Marshal(v, json.Deterministic(true))
	return string(b)
}
