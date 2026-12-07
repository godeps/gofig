//go:build gofig_native && cgo

package canvas

import (
	"bytes"
	"encoding/base64"
	"encoding/json/v2"
	"image"
	"image/color"
	"image/png"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

func TestPublishedFigJamConnectorLineExport(t *testing.T) {
	native := jamSlotTestNative(t)
	goWorker, _, _, _ := startCanvasFixture(t, native, 3)
	type exportWorker struct {
		name    string
		backend Backend
	}
	workers := []exportWorker{{name: "go", backend: goWorker}}
	if bin := os.Getenv("GOFIG_TEST_TS_WORKER"); bin != "" {
		tsWorker, _, _, _ := startCanvasFixture(t, Local{Executable: bin}, 3)
		workers = append(workers, exportWorker{name: "ts", backend: tsWorker})
	}
	p := jamParentParity{evidence: os.Getenv("GOFIG_TEST_FIGJAM_LINE_ARTIFACTS")}
	const elbow = `<Connector from={{x:0,y:0}} to={{x:355,y:185}} stroke="#757575">Original label</Connector>`
	const markJSX = `<Rectangle x={390} y={60} w={20} h={11} bg="#FF0000"/>`
	cases := []struct {
		name, jsx                    string
		mark, includeHost, roundtrip bool
		scale, maxEdge, opacity      float64
		size                         image.Point
		alpha                        image.Rectangle
		pixels                       map[image.Point]color.NRGBA
	}{
		{name: "nominal", jsx: elbow, size: image.Pt(402, 232), alpha: image.Rect(21, 21, 381, 223)},
		{name: "straight", jsx: `<Connector from={{x:40,y:55}} to={{x:240,y:55}} line="straight"/>`, size: image.Pt(247, 47)},
		{
			name: "weighted-cap", roundtrip: true, size: image.Pt(163, 133), alpha: image.Rect(24, 24, 121, 91),
			jsx: `<Connector from={{x:-30,y:42}} to={{x:40,y:82}} line="straight" strokeWidth={8} startCap="CIRCLE_FILLED" endCap="NONE"/>`,
			pixels: map[image.Point]color.NRGBA{
				image.Pt(35, 42): {R: 117, G: 117, B: 117, A: 255},
				image.Pt(25, 25): {},
			},
		},
		{
			name: "dashed-arrow", size: image.Pt(247, 47), alpha: image.Rect(21, 8, 226, 38),
			jsx: `<Connector from={{x:40,y:55}} to={{x:240,y:55}} line="straight" stroke="#356AB0" dashPattern={[12,10]}/>`,
			pixels: map[image.Point]color.NRGBA{
				image.Pt(26, 23):  {R: 53, G: 106, B: 176, A: 255},
				image.Pt(40, 23):  {},
				image.Pt(211, 11): {R: 53, G: 106, B: 176, A: 255},
				image.Pt(221, 20): {R: 53, G: 106, B: 176, A: 255},
			},
		},
		{
			name: "filled-triangle", opacity: .5, size: image.Pt(293, 293), alpha: image.Rect(42, 42, 263, 263),
			jsx: `<Connector from={{x:40,y:55}} to={{x:240,y:255}} line="straight" stroke="#2266B3" strokeWidth={8} endCap="TRIANGLE_FILLED"/>`,
			pixels: map[image.Point]color.NRGBA{
				image.Pt(253, 237): {R: 34, G: 102, B: 179, A: 128},
				image.Pt(160, 160): {R: 34, G: 102, B: 179, A: 128},
				image.Pt(254, 242): {},
			},
		},
		{
			name: "thin-no-caps", size: image.Pt(356, 186),
			jsx: `<Connector from={{x:0,y:0}} to={{x:355,y:185}} strokeWidth={1} startCap="NONE" endCap="NONE"/>`,
		},
		{name: "scaled", jsx: elbow, scale: 2, size: image.Pt(803, 463)},
		{name: "max-edge", jsx: elbow, scale: 2, maxEdge: 355, size: image.Pt(402, 232)},
		{name: "multi", jsx: elbow, mark: true, size: image.Pt(434, 232), alpha: image.Rect(21, 21, 434, 223)},
		{name: "multi-max-edge", jsx: elbow, mark: true, scale: 2, maxEdge: 205, size: image.Pt(217, 116)},
		{
			name: "host-and-line", jsx: elbow, includeHost: true,
			size: image.Pt(402, 232), alpha: image.Rect(21, 21, 381, 223),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, worker := range workers {
				t.Run(worker.name, func(t *testing.T) {
					s, dir := p.open(t, worker.backend, worker.name, "")
					host := jamSlotsRender(t, s, tc.jsx)
					line := host.Children[0]
					if tc.opacity != 0 {
						jamParentTool(t, s, "update_node", map[string]any{"id": line, "opacity": tc.opacity})
					}
					ids := []string{line}
					var hostOnly image.Image
					if tc.includeHost {
						hostOnly = jamLinePNG(t, s, dir, "host-only", map[string]any{"ids": []string{host.ID}})
						// 沿用发布版基准的选择顺序。
						ids = append(ids, host.ID)
					}
					if tc.mark {
						mark := jamParentRender(t, s, map[string]any{"jsx": markJSX})
						ids = []string{mark, host.Children[0]}
					}
					args := map[string]any{"ids": ids, "format": "PNG"}
					if tc.scale != 0 {
						args["scale"] = tc.scale
					}
					if tc.maxEdge != 0 {
						args["maxEdge"] = tc.maxEdge
					}
					img := jamLinePNG(t, s, dir, "line", args)
					if tc.includeHost {
						lineOnly := jamLinePNG(t, s, dir, "line-only", map[string]any{"ids": []string{line}})
						if !sameJamLinePixels(img, lineOnly) {
							t.Error("同时选择宿主和 Line 的像素必须与只选择 Line 一致")
						}
						if worker.name == "go" {
							reversed := jamLinePNG(t, s, dir, "host-first", map[string]any{"ids": []string{host.ID, line}})
							if !sameJamLinePixels(img, reversed) {
								t.Error("选择顺序改变了 Line 导出")
							}
						}
						after := jamLinePNG(t, s, dir, "host-after", map[string]any{"ids": []string{host.ID}})
						if sameJamLinePixels(img, hostOnly) || !sameJamLinePixels(hostOnly, after) {
							t.Error("宿主单独导出时应继续绘制标签和底板")
						}
						mark := jamParentRender(t, s, map[string]any{"jsx": markJSX})
						withSibling := jamLinePNG(t, s, dir, "line-sibling", map[string]any{"ids": []string{line, mark}})
						all := jamLinePNG(t, s, dir, "host-line-sibling", map[string]any{"ids": []string{line, mark, host.ID}})
						if !sameJamLinePixels(withSibling, all) {
							t.Error("移除宿主时应保留无关的同级选区")
						}
					}
					for point, want := range tc.pixels {
						if got := color.NRGBAModel.Convert(img.At(point.X, point.Y)); got != want {
							t.Errorf("像素 %v = %v，期望 %v", point, got, want)
						}
					}
					bounds := img.Bounds()
					var alpha image.Rectangle
					for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
						for x := bounds.Min.X; x < bounds.Max.X; x++ {
							_, _, _, a := img.At(x, y).RGBA()
							if a != 0 {
								alpha = alpha.Union(image.Rect(x, y, x+1, y+1))
							}
						}
					}
					t.Logf("PNG %v, alpha %v, 透明留白 左上 %v 右下 %v", bounds.Size(), alpha, alpha.Min, bounds.Max.Sub(alpha.Max))
					if bounds.Size() != tc.size || alpha.Empty() {
						t.Errorf("导出尺寸 %v，期望 %v，alpha %v", bounds.Size(), tc.size, alpha)
					}
					if !tc.alpha.Empty() && alpha != tc.alpha {
						t.Errorf("非透明像素范围 %v，期望 %v", alpha, tc.alpha)
					}
					if tc.roundtrip && worker.name == "go" {
						control, controlDir := p.open(t, worker.backend, worker.name+"-control", "")
						jamSlotsRender(t, control, tc.jsx)
						withoutExport := jamParentSave(t, control, controlDir)
						control.Close()
						withExport := jamParentSave(t, s, dir)
						s.Close()
						want := jamParentRecords(t, jamParentReadFIG(t, withoutExport))
						got := jamParentRecords(t, jamParentReadFIG(t, withExport))
						if !maps.EqualFunc(got, want, func(a, b map[string][]byte) bool {
							return maps.EqualFunc(a, b, bytes.Equal)
						}) {
							t.Error("导出改变了保存往返后的源记录")
						}
						reopened, _ := p.open(t, worker.backend, worker.name+"-reopened", withExport)
						if got := jamParentNode(t, reopened, host.ID); got.Kind != "CONNECTOR" {
							t.Fatalf("往返后的宿主 = %+v", got)
						}
					}
				})
			}
		})
	}
}

func jamLinePNG(t *testing.T, s Session, dir, name string, args map[string]any) image.Image {
	t.Helper()
	reply, _ := jamParentTool(t, s, "export_image", args)
	if reply.Image == nil {
		t.Fatalf("缺少 %s 导出图像: %s", name, reply.Text)
	}
	raw, err := base64.StdEncoding.DecodeString(reply.Image.Base64)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".png"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	return img
}

func sameJamLinePixels(a, b image.Image) bool {
	if a.Bounds() != b.Bounds() {
		return false
	}
	for y := range a.Bounds().Dy() {
		for x := range a.Bounds().Dx() {
			ar, ag, ab, aa := a.At(x, y).RGBA()
			br, bg, bb, ba := b.At(x, y).RGBA()
			if ar != br || ag != bg || ab != bb || aa != ba {
				return false
			}
		}
	}
	return true
}

func TestPublishedFigJamGeneratedChildren(t *testing.T) {
	bin := os.Getenv("GOFIG_TEST_TS_WORKER")
	if bin == "" {
		t.Skip("设置 GOFIG_TEST_TS_WORKER 运行发布版往返")
	}
	native := jamSlotTestNative(t)
	goWorker, _, _, _ := startCanvasFixture(t, native, 3)
	tsWorker, _, _, _ := startCanvasFixture(t, Local{Executable: bin}, 3)
	parity := jamParentParity{
		goWorker: goWorker, tsWorker: tsWorker,
		evidence: os.Getenv("GOFIG_TEST_FIGJAM_SLOT_ARTIFACTS"),
	}
	cases := []struct {
		name, kind, jsx string
		slots, texts    []string
		insert          bool
	}{
		{
			name: "sticky", kind: "STICKY",
			jsx:   `<Sticky name="Host" x={42} y={65} color="blue" author="Ada">Original body</Sticky>`,
			slots: []string{"TEXT:Text", "TEXT:Author"}, texts: []string{"Ada"},
		},
		{
			name: "shape", kind: "SHAPE_WITH_TEXT",
			jsx:   `<Shape name="Host" x={42} y={65} w={176} h={136} bg="#A8DAFF">Original shape</Shape>`,
			slots: []string{"TEXT:Text"},
		},
		{
			name: "connector", kind: "CONNECTOR",
			jsx:   `<Connector name="Host" from={{x:0,y:0}} to={{x:355,y:185}} stroke="#757575">Original label</Connector>`,
			slots: []string{"VECTOR:Line", "RECTANGLE:Label background", "TEXT:Label"}, texts: []string{"Original label"},
			insert: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, run := range []struct {
				name   string
				worker Backend
			}{{name: "ts", worker: tsWorker}, {name: "go", worker: goWorker}} {
				t.Run(run.name, func(t *testing.T) {
					s, dir := parity.open(t, run.worker, run.name+"-slot", "")
					fresh := jamSlotsRender(t, s, tc.jsx)
					before := jamParentNode(t, s, fresh.ID)
					if before.Kind != tc.kind || len(before.Children) != 0 || len(fresh.Children) != len(tc.slots) {
						t.Fatalf("宿主 = %+v，render = %+v", before, fresh)
					}
					for i, id := range fresh.Children {
						slot := jamParentNode(t, s, id)
						if slot.Kind+":"+slot.Name != tc.slots[i] {
							t.Fatalf("槽 %s = %+v", id, slot)
						}
						if slot.Kind == "VECTOR" && slot.Properties["cornerRadius"] != float64(24) {
							t.Fatalf("连接线的源圆角 = %+v", slot.Properties)
						}
						_, jsx := jamParentTool(t, s, "get_jsx", map[string]any{"id": id})
						if !strings.Contains(jsx["jsx"], slot.Name) {
							t.Fatal(jsx)
						}
						jamParentShot(t, s, id, dir, "slot-"+id)
					}
					jamParentAssertUnchanged(t, s, fresh.ID, before)
					jamParentReject(t, s, "delete_node", map[string]any{"id": fresh.Children[0]})
					if run.name == "go" {
						jamParentReject(t, s, "render", map[string]any{"replace_id": fresh.Children[0], "jsx": `<Unsupported/>`})
						jamParentAssertUnchanged(t, s, fresh.ID, before)
						jamParentNode(t, s, fresh.Children[0])
					}

					wantSlots := slices.Clone(tc.slots)
					wantIDs := slices.Clone(fresh.Children)
					if tc.insert {
						child := jamParentRender(t, s, map[string]any{"parent_id": fresh.ID, "insert_index": 0, "jsx": figJamChildJSX})
						wantSlots = slices.Insert(wantSlots, 0, "RECTANGLE:Unique Child")
						wantIDs = slices.Insert(wantIDs, 0, child)
					} else {
						child := jamParentRender(t, s, map[string]any{"replace_id": fresh.Children[0], "jsx": figJamChildJSX})
						wantSlots[0], wantIDs[0] = "RECTANGLE:Unique Child", child
						jamParentReject(t, s, "get_node", map[string]any{"id": fresh.Children[0]})
					}
					path := jamParentSave(t, s, dir)
					s.Close()
					got := parity.reopen(t, run.name, path, fresh.ID, wantSlots, tc.texts)
					jamParentSameBox(t, before, got)
					for i, child := range got.Children {
						if child.ID != wantIDs[i] {
							t.Fatalf("第 %d 层 ID = %s，期望 %s", i, child.ID, wantIDs[i])
						}
					}
					doc := jamParentReadFIG(t, path)
					host, err := figcodec.ParseID(fresh.ID)
					if err != nil {
						t.Fatal(err)
					}
					saved, _ := doc.Node(host)
					if saved.Kind != "FRAME" || len(saved.Children) != len(wantIDs) {
						t.Fatalf("保存后的宿主 = %+v", saved)
					}
					t.Run("style", func(t *testing.T) {
						parity.checkGeneratedStyle(t, run.worker, tc.jsx, tc.kind)
					})
					t.Run("move", func(t *testing.T) {
						parity.checkGeneratedMove(t, run.worker, tc.jsx, tc.kind, tc.slots[1:])
					})
				})
			}
		})
	}
}

func (p jamParentParity) checkGeneratedStyle(t *testing.T, worker Backend, jsx, kind string) {
	t.Helper()
	s, dir := p.open(t, worker, "style", "")
	fresh := jamSlotsRender(t, s, jsx)
	label, fill := fresh.Children[0], fresh.Children[0]
	if kind == "CONNECTOR" {
		label = fresh.Children[2]
	}
	jamParentTool(t, s, "set_text", map[string]any{"id": label, "text": "Touched child"})
	jamParentTool(t, s, "set_fill", map[string]any{"id": fill, "color": "#1A592B"})
	jamParentTool(t, s, "update_node", map[string]any{"id": label, "opacity": .61})
	jamParentTool(t, s, "set_text_properties", map[string]any{"id": label, "text_decoration": "UNDERLINE"})
	got := jamParentNode(t, s, label)
	opacity, ok := got.Properties["opacity"].(float64)
	if got.Characters != "Touched child" || got.Properties["textDecoration"] != "UNDERLINE" || !ok || float32(opacity) != .61 {
		t.Fatalf("当前会话槽的编辑结果 = %+v", got)
	}
	_, jsxFields := jamParentTool(t, s, "get_jsx", map[string]any{"id": fill})
	if !strings.Contains(strings.ToUpper(jsxFields["jsx"]), "#1A592B") {
		t.Fatal(jsxFields)
	}
	host := jamParentNode(t, s, fresh.ID)
	if host.Kind != kind || len(host.Children) != 0 {
		t.Fatalf("非结构编辑改变了宿主: %+v", host)
	}
	jamParentShot(t, s, label, dir, "styled-text")
	path := jamParentSave(t, s, dir)
	s.Close()
	doc := jamParentReadFIG(t, path)
	id, err := figcodec.ParseID(fresh.ID)
	if err != nil {
		t.Fatal(err)
	}
	frame, err := doc.GeneratedFrame(t.Context(), id)
	if err != nil || frame == nil {
		t.Fatalf("保存后的 FigJam: %+v, %v", frame, err)
	}
	labelFields := frame.Slots[1].Authored
	source, _ := labelFields["textData"].(map[string]any)
	if source["characters"] != "Touched child" || labelFields["textDecoration"] != "UNDERLINE" || labelFields["opacity"] != nil {
		t.Fatalf("保存后的文字槽 = %+v", labelFields)
	}
	if kind == "CONNECTOR" {
		if frame.Slots[0].Authored["fillPaints"] != nil {
			t.Fatal("连接线路径在原生 FigJam 保存中保留了临时填充")
		}
	} else {
		values, _ := labelFields["fillPaints"].([]any)
		paints, err := doc.DecodePaintPayload(t.Context(), values)
		if err != nil || len(paints) != 1 || paints[0].Color != (figcodec.Color{R: 26.0 / 255, G: 89.0 / 255, B: 43.0 / 255, A: 1}) {
			t.Fatalf("保存后的文字填充 = %+v, %v", paints, err)
		}
	}
	for _, engine := range []Backend{worker, p.tsWorker} {
		reopen, _ := p.open(t, engine, "style-reopen", path)
		jamParentReject(t, reopen, "get_node", map[string]any{"id": label})
		_, fields := jamParentTool(t, reopen, "get_jsx", map[string]any{"id": fresh.ID})
		if !strings.Contains(fields["jsx"], "Touched child") || jamParentNode(t, reopen, fresh.ID).Kind != kind {
			t.Fatal(fields)
		}
		reopen.Close()
		if worker == p.tsWorker {
			break
		}
	}
}

func TestNativeGeneratedSelectionAndExport(t *testing.T) {
	native := jamSlotTestNative(t)
	p := jamParentParity{}
	s, _ := p.open(t, native, "scope", "")
	view := s.(*nativeSession)
	fresh := jamSlotsRender(t, s, `<Sticky author="Ada">Original body</Sticky>`)
	other := jamSlotsRender(t, s, `<Shape x={410}>Unrelated</Shape>`)
	child := fresh.Children[0]
	selected, err := figcodec.ParseID(child)
	if err != nil {
		t.Fatal(err)
	}
	// 选区已在本会话中存在，验证直接读取和以槽为边界的权限。
	view.spec.SelectionIDs = []string{child}
	view.selection = []figcodec.ID{selected}
	owner := mustGeneratedTestID(t, fresh.ID)
	before, err := view.doc.GeneratedFrame(t.Context(), owner)
	if err != nil {
		t.Fatal(err)
	}
	reply, _ := jamParentTool(t, s, "get_selection", map[string]any{"depth": 2})
	var selection struct {
		Nodes []nativeNodeInfo `json:"selection"`
	}
	if err := json.Unmarshal([]byte(reply.Text), &selection); err != nil || len(selection.Nodes) != 1 ||
		selection.Nodes[0].ID != child || selection.Nodes[0].Characters != "Original body" {
		t.Fatalf("选中的生成槽 = %s: %v", reply.Text, err)
	}
	jamParentTool(t, s, "set_text", map[string]any{"id": child, "text": "Scoped edit"})
	jamParentReject(t, s, "set_text", map[string]any{"id": other.Children[0], "text": "Unrelated edit"})
	jamParentReject(t, s, "replace_colors", map[string]any{
		"root_id": other.Children[0], "mappings": []map[string]string{{"from": "#000000", "to": "#112233"}},
	})
	jamParentReject(t, s, "render", map[string]any{"replace_id": child, "jsx": figJamChildJSX})
	if got := jamParentNode(t, s, other.Children[0]); got.Characters != "Unrelated" {
		t.Fatalf("选区外的图层 = %+v", got)
	}
	for _, tc := range []struct{ format, mime string }{
		{format: "PNG", mime: "image/png"}, {format: "JPG", mime: "image/jpeg"}, {format: "WEBP", mime: "image/webp"},
	} {
		t.Run(tc.format, func(t *testing.T) {
			slot, _ := jamParentTool(t, s, "export_image", map[string]any{"ids": []string{child}, "format": tc.format})
			if slot.Image == nil || slot.Image.MIME != tc.mime {
				t.Fatalf("槽导出 = %+v", slot.Image)
			}
			host, _ := jamParentTool(t, s, "export_image", map[string]any{"ids": []string{fresh.ID}, "format": tc.format})
			both, _ := jamParentTool(t, s, "export_image", map[string]any{"ids": []string{fresh.ID, child}, "format": tc.format})
			mixed, _ := jamParentTool(t, s, "export_image", map[string]any{"ids": []string{other.ID, child}, "format": tc.format})
			if host.Image == nil || mixed.Image == nil || both.Image == nil ||
				host.Image.Base64 != both.Image.Base64 || slot.Image.Base64 == mixed.Image.Base64 {
				t.Fatal("混合导出的祖先覆盖或独立槽选择无效")
			}
		})
	}
	view.spec.SelectionIDs = []string{fresh.ID}
	view.selection = []figcodec.ID{mustGeneratedTestID(t, fresh.ID)}
	jamParentTool(t, s, "update_node", map[string]any{"id": child, "name": "Renamed", "opacity": .61})
	jamParentTool(t, s, "set_stroke", map[string]any{"id": child, "color": "#123456", "weight": 2})
	jamParentTool(t, s, "set_layout_child", map[string]any{"id": child, "positioning": "ABSOLUTE"})
	after, err := view.doc.GeneratedFrame(t.Context(), owner)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before.Fields, after.Fields) ||
		!reflect.DeepEqual(before.Slots[0], after.Slots[0]) || !reflect.DeepEqual(before.Slots[2], after.Slots[2]) {
		t.Fatal("非结构编辑改变了宿主元数据或未编辑的槽")
	}
	jamParentRender(t, s, map[string]any{"parent_id": fresh.ID, "jsx": figJamChildJSX})
	physical, _ := view.doc.Node(selected)
	if physical.Name != "Renamed" || physical.Opacity != .61 || !physical.LayoutAbsolute || physical.StrokeWeight != 2 {
		t.Fatalf("结构编辑未保留会话字段: %+v", physical)
	}
	replacement, _ := jamParentTool(t, s, "render", map[string]any{
		"replace_id": fresh.ID, "jsx": `<Sticky author="Grace">Replacement</Sticky>`,
	})
	var updated jamSlotRenderResult
	if err := json.Unmarshal([]byte(replacement.Text), &updated); err != nil || len(updated.Children) != 2 || updated.ID == fresh.ID {
		t.Fatalf("替换宿主 = %s: %v", replacement.Text, err)
	}
	jamParentReject(t, s, "get_node", map[string]any{"id": child})
	if got := jamParentNode(t, s, updated.Children[0]); got.Characters != "Replacement" {
		t.Fatalf("替换后返回的槽 = %+v", got)
	}
}

func jamSlotTestNative(t *testing.T) Native {
	t.Helper()
	manifest := os.Getenv("GOFIG_TEST_FONT_MANIFEST")
	if manifest == "" {
		t.Skip("设置 GOFIG_TEST_FONT_MANIFEST 运行 FigJam 图层测试")
	}
	fonts, family, err := figrender.LoadFontManifest(manifest, "Inter")
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := figrender.NewRenderer(fonts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(renderer.Close)
	return Native{Renderer: renderer, Font: family}
}

func mustGeneratedTestID(t *testing.T, raw string) figcodec.ID {
	t.Helper()
	id, err := figcodec.ParseID(raw)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (p jamParentParity) checkGeneratedMove(t *testing.T, worker Backend, jsx, kind string, remaining []string) {
	t.Helper()
	s, dir := p.open(t, worker, "move", "")
	destination := jamParentRender(t, s, map[string]any{"jsx": `<Frame name="Other" x={450} w={400} h={300}/>`})
	fresh := jamSlotsRender(t, s, jsx)
	first := fresh.Children[0]
	jamParentReject(t, s, "reparent_node", map[string]any{"id": first, "parent_id": fresh.ID})
	if host := jamParentNode(t, s, fresh.ID); host.Kind != kind || len(host.Children) != 0 {
		t.Fatalf("拒绝的移动修改了宿主: %+v", host)
	}
	jamParentTool(t, s, "update_node", map[string]any{"id": first, "opacity": .61})
	before := jamParentNode(t, s, first)
	jamParentTool(t, s, "reparent_node", map[string]any{"id": first, "parent_id": destination})
	path := jamParentSave(t, s, dir)
	s.Close()
	reopened, _ := p.open(t, p.tsWorker, "move-reopen", path)
	host, target := jamParentNode(t, reopened, fresh.ID), jamParentNode(t, reopened, destination)
	if host.Kind != "FRAME" || len(host.Children) != len(remaining) ||
		len(target.Children) != 1 || target.Children[0].ID != first {
		t.Fatalf("移动后的宿主 = %+v，目标 = %+v", host, target)
	}
	for i, slot := range host.Children {
		if slot.ID != fresh.Children[i+1] || slot.Kind+":"+slot.Name != remaining[i] {
			t.Fatalf("保留槽 = %+v，期望 %s", slot, remaining[i])
		}
	}
	got := target.Children[0]
	jamParentSameBox(t, before, got)
	if opacity, ok := got.Properties["opacity"].(float64); !ok || float32(opacity) != .61 {
		t.Fatalf("物理层的透明度 = %+v", got)
	}
}

type jamSlotRenderResult struct {
	ID       string   `json:"id"`
	Children []string `json:"children"`
}

func jamSlotsRender(t *testing.T, s Session, jsx string) jamSlotRenderResult {
	t.Helper()
	reply, _ := jamParentTool(t, s, "render", map[string]any{"jsx": jsx})
	var fresh jamSlotRenderResult
	if err := json.Unmarshal([]byte(reply.Text), &fresh); err != nil || fresh.ID == "" {
		t.Fatalf("render = %s: %v", reply.Text, err)
	}
	return fresh
}

func TestPublishedFigJamGeneratedSlotFields(t *testing.T) {
	bin := os.Getenv("GOFIG_TEST_TS_WORKER")
	if bin == "" {
		t.Skip("设置 GOFIG_TEST_TS_WORKER 运行发布版往返")
	}
	goWorker, _, _, _ := startCanvasFixture(t, jamSlotTestNative(t), 3)
	tsWorker, _, _, _ := startCanvasFixture(t, Local{Executable: bin}, 3)
	parity := jamParentParity{
		goWorker: goWorker, tsWorker: tsWorker,
		evidence: os.Getenv("GOFIG_TEST_FIGJAM_SLOT_ARTIFACTS"),
	}
	for _, tc := range []struct {
		name, kind, jsx string
		labelIndex      int
	}{
		{name: "sticky", kind: "STICKY", jsx: `<Sticky name="Host" author="Ada">Original body</Sticky>`},
		{name: "shape", kind: "SHAPE_WITH_TEXT", jsx: `<Shape name="Host" w={176} h={136}>Original shape</Shape>`},
		{name: "connector", kind: "CONNECTOR", labelIndex: 2,
			jsx: `<Connector name="Host" from={{x:0,y:0}} to={{x:355,y:185}} stroke="#757575">Original label</Connector>`},
		{name: "markdown-gradient", kind: "STICKY", jsx: `<Sticky name="Host" author="Ada">Original body</Sticky>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, run := range []struct {
				name   string
				worker Backend
			}{{name: "ts", worker: tsWorker}, {name: "go", worker: goWorker}} {
				t.Run(run.name, func(t *testing.T) {
					s, dir := parity.open(t, run.worker, run.name+"-fields", "")
					fresh := jamSlotsRender(t, s, tc.jsx)
					host := jamParentNode(t, s, fresh.ID)
					hostID := mustGeneratedTestID(t, fresh.ID)
					label := fresh.Children[tc.labelIndex]
					original := jamParentNode(t, s, label)
					rich := tc.name == "markdown-gradient"
					expectedText := original.Characters
					if rich {
						_, text := jamParentTool(t, s, "set_text", map[string]any{
							"id": label, "markdown": true, "text": "# New\n- A **strong** sample",
						})
						expectedText = "New\nA strong sample"
						if text["text"] != expectedText {
							t.Fatal(text)
						}
						jamParentTool(t, s, "set_fill", map[string]any{
							"id": label, "gradient": "left-right", "color": "#9D0719", "color_end": "#237A52",
						})
					} else {
						checkJamSlotFieldTools(t, s, label)
						checkJamSlotResize(t, s, label, tc.kind, original.Width)
						jamParentTool(t, s, "set_layout_child", map[string]any{
							"id": label, "positioning": "ABSOLUTE", "align_self": "MAX", "grow": 2,
						})
					}
					if tc.kind == "CONNECTOR" {
						jamParentTool(t, s, "set_stroke", map[string]any{
							"id": fresh.Children[0], "color": "#123456", "weight": 7, "align": "OUTSIDE",
						})
						jamParentTool(t, s, "set_fill", map[string]any{"id": fresh.Children[1], "color": "#ABCDEF"})
					}
					jamParentAssertUnchanged(t, s, fresh.ID, host)
					path := jamParentSave(t, s, dir)
					s.Close()
					doc := jamParentReadFIG(t, path)
					saved, _ := doc.Node(hostID)
					if saved.Kind != tc.kind || saved.Name != host.Name || len(saved.Children) != 0 {
						t.Fatalf("保存后的宿主 = %+v", saved)
					}
					for _, child := range fresh.Children {
						if _, found := doc.Node(mustGeneratedTestID(t, child)); found {
							t.Fatalf("槽 %s 写成了物理记录", child)
						}
					}
					frame, err := doc.GeneratedFrame(t.Context(), hostID)
					if err != nil || frame == nil {
						t.Fatalf("生成槽 = %+v, %v", frame, err)
					}
					slot := frame.Slots[1].Authored
					source, _ := slot["textData"].(map[string]any)
					if source["characters"] != expectedText {
						t.Fatalf("保存文字 = %+v", source)
					}
					if tc.kind == "STICKY" {
						author, _ := frame.Slots[2].Authored["textData"].(map[string]any)
						if author["characters"] != "Ada" {
							t.Fatal(author)
						}
					}
					if rich {
						checkJamSlotRichSource(t, slot)
					} else {
						checkJamSlotCommonSource(t, slot)
						if tc.kind != "SHAPE_WITH_TEXT" {
							size, _ := frame.Slots[1].Derived["size"].(map[string]any)
							if size["y"] != float32(107) || slot["textAutoResize"] != "NONE" {
								t.Fatalf("保存后的固定尺寸 = %+v，模式 = %v", size, slot["textAutoResize"])
							}
						}
					}
					if tc.kind == "CONNECTOR" {
						line, plate := frame.Slots[0].Authored, frame.Slots[2].Authored
						if line["strokeWeight"] != float32(7) ||
							line["strokeAlign"] != nil && line["strokeAlign"] != "CENTER" {
							t.Fatal(line)
						}
						checkJamSlotPaint(t, line, "strokePaints", 0x123456)
						checkJamSlotPaint(t, plate, "fillPaints", 0xABCDEF)
					}
					for _, reader := range []Backend{goWorker, tsWorker} {
						reopened, _ := parity.open(t, reader, "fields-reopen", path)
						jamParentReject(t, reopened, "get_node", map[string]any{"id": label})
						got := jamParentNode(t, reopened, fresh.ID)
						if got.Kind != tc.kind || got.Name != host.Name || len(got.Children) != 0 {
							t.Fatalf("重开后的宿主 = %+v", got)
						}
						_, fields := jamParentTool(t, reopened, "get_jsx", map[string]any{"id": fresh.ID})
						fragments := strings.Fields(expectedText)
						if rich {
							fragments = append(fragments, "<Paragraph", "<Span", "unordered")
						}
						if tc.kind == "CONNECTOR" {
							fragments = append(fragments, "#123456", "strokeWidth={7}")
						}
						for _, fragment := range fragments {
							if !strings.Contains(fields["jsx"], fragment) {
								t.Fatal(fields)
							}
						}
						reopened.Close()
					}
				})
			}
		})
	}
}

func checkJamSlotFieldTools(t *testing.T, s Session, label string) {
	t.Helper()
	jamParentTool(t, s, "update_node", map[string]any{
		"id": label, "name": "Edited nested label", "font_size": 22, "font_weight": 700, "opacity": .61,
	})
	jamParentTool(t, s, "set_text_properties", map[string]any{
		"id": label, "align_horizontal": "RIGHT", "align_vertical": "BOTTOM",
		"direction": "RTL", "text_decoration": "UNDERLINE",
	})
	jamParentTool(t, s, "set_stroke", map[string]any{"id": label, "color": "#47B773", "weight": 2})
	jamParentReject(t, s, "update_node", map[string]any{"id": label, "name": "Invalid", "font_size": 0})
	got := jamParentNode(t, s, label)
	opacity, _ := got.Properties["opacity"].(float64)
	if got.Name != "Edited nested label" || float32(opacity) != .61 || got.Properties["fontSize"] != float64(22) ||
		got.Properties["fontWeight"] != float64(700) || got.Properties["textDirection"] != "RTL" ||
		got.Properties["textAlignHorizontal"] != "RIGHT" || got.Properties["textAlignVertical"] != "BOTTOM" ||
		got.Properties["textDecoration"] != "UNDERLINE" || got.Properties["strokes"] == nil {
		t.Fatalf("当前会话字段 = %+v", got)
	}

	reply, _ := jamParentTool(t, s, "get_palette", map[string]any{"root_id": label})
	var palette nativePaletteResult
	if err := json.Unmarshal([]byte(reply.Text), &palette); err != nil {
		t.Fatal(err)
	}
	if palette.RootID != label || palette.TotalNodes != 1 || palette.SkippedNodes != 0 || len(palette.Colors) != 2 ||
		!slices.ContainsFunc(palette.Colors, func(c paletteColor) bool { return c.Hex == "#000000" && c.Fills == 1 && c.Nodes == 1 }) ||
		!slices.ContainsFunc(palette.Colors, func(c paletteColor) bool { return c.Hex == "#47B773" && c.Strokes == 1 && c.Nodes == 1 }) {
		t.Fatalf("生成槽色板 = %+v", palette)
	}
	reply, _ = jamParentTool(t, s, "replace_colors", map[string]any{
		"root_id": label, "mappings": []map[string]string{
			{"from": "#000000", "to": "#973A41"}, {"from": "#47B773", "to": "#AB6520"}, {"from": "#112233", "to": "#332211"},
		},
	})
	var result nativePaletteResult
	if err := json.Unmarshal([]byte(reply.Text), &result); err != nil {
		t.Fatal(err)
	}
	if result.RootID != label || result.UpdatedNodes != 1 || result.SkippedNodes != 0 ||
		!slices.Equal(result.UnmatchedSources, []string{"#112233"}) ||
		!slices.Equal(result.Mappings, []requestedColor{
			{From: "#000000", To: "#973A41", Fills: 1},
			{From: "#47B773", To: "#AB6520", Strokes: 1},
			{From: "#112233", To: "#332211"},
		}) {
		t.Fatalf("生成槽换色 = %+v", result)
	}
}

func checkJamSlotResize(t *testing.T, s Session, label, kind string, originalWidth float32) {
	t.Helper()
	// 便签的宽度由模板拉伸，文本形状的两个轴均由模板控制。
	jamParentReject(t, s, "update_node", map[string]any{"id": label, "x": 70})
	before := jamParentNode(t, s, label)
	jamParentTool(t, s, "update_node", map[string]any{"id": label, "width": 61, "height": 107})
	got := jamParentNode(t, s, label)
	wantWidth, wantHeight := originalWidth, float32(107)
	wantAutoResize := "NONE"
	switch kind {
	case "CONNECTOR":
		wantWidth = 61
	case "SHAPE_WITH_TEXT":
		wantHeight = before.Height
		wantAutoResize = "HEIGHT"
	}
	if got.Width != wantWidth || got.Height != wantHeight || got.Properties["textAutoResize"] != wantAutoResize {
		t.Fatalf("更新后的尺寸 = %+v，期望 %g × %g / %s", got, wantWidth, wantHeight, wantAutoResize)
	}
}

func checkJamSlotCommonSource(t *testing.T, slot map[string]any) {
	t.Helper()
	font, _ := slot["fontName"].(map[string]any)
	if font["family"] != "Inter" || font["style"] != "Bold" || slot["fontSize"] != float32(22) ||
		slot["textAlignHorizontal"] != "RIGHT" || slot["textAlignVertical"] != "BOTTOM" || slot["textDecoration"] != "UNDERLINE" {
		t.Fatalf("保存后的排版 = %+v", slot)
	}
	for _, name := range []string{"name", "opacity", "pluginData", "strokePaints", "strokeWeight", "stackPositioning", "stackChildAlignSelf", "stackChildPrimaryGrow"} {
		if _, exists := slot[name]; exists {
			t.Fatalf("会话字段 %s 写入了模板槽", name)
		}
	}
	checkJamSlotPaint(t, slot, "fillPaints", 0x973A41)
}

func checkJamSlotPaint(t *testing.T, slot map[string]any, field string, rgb uint32) {
	t.Helper()
	paints, _ := slot[field].([]any)
	if len(paints) != 1 {
		t.Fatalf("%s = %+v", field, paints)
	}
	paint, _ := paints[0].(map[string]any)
	color, _ := paint["color"].(map[string]any)
	if paint["type"] != "SOLID" || color["r"] != float32(rgb>>16)/255 ||
		color["g"] != float32(rgb>>8&255)/255 || color["b"] != float32(rgb&255)/255 {
		t.Fatalf("%s = %+v", field, paints)
	}
}

func checkJamSlotRichSource(t *testing.T, slot map[string]any) {
	t.Helper()
	text, _ := slot["textData"].(map[string]any)
	runs, _ := text["styleOverrideTable"].([]any)
	lines, _ := text["lines"].([]any)
	if len(runs) != 2 || len(lines) != 2 || lines[1].(map[string]any)["lineType"] != "UNORDERED_LIST" {
		t.Fatalf("Markdown 样式或段落丢失: %+v", text)
	}
	paints, _ := slot["fillPaints"].([]any)
	if len(paints) != 1 {
		t.Fatal(paints)
	}
	paint := paints[0].(map[string]any)
	stops, _ := paint["stops"].([]any)
	if paint["type"] != "GRADIENT_LINEAR" || len(stops) != 2 {
		t.Fatal(paint)
	}
	for i, red := range []float32{157.0 / 255, 35.0 / 255} {
		stop := stops[i].(map[string]any)
		if stop["position"] != float32(i) || stop["color"].(map[string]any)["r"] != red {
			t.Fatal(stop)
		}
	}
}
