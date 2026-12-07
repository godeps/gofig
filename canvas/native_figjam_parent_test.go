//go:build gofig_native && cgo

package canvas

import (
	"bytes"
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
	figrender "github.com/godeps/gofig/render"
)

const figJamChildJSX = `<Rectangle name="Unique Child" x={9} y={7} w={37} h={24} bg="#EF3465"/>`

func TestPublishedFigJamRenderParent(t *testing.T) {
	bin, manifest := os.Getenv("GOFIG_TEST_TS_WORKER"), os.Getenv("GOFIG_TEST_FONT_MANIFEST")
	if bin == "" || manifest == "" {
		t.Skip("设置 GOFIG_TEST_TS_WORKER 和 GOFIG_TEST_FONT_MANIFEST 运行发布版往返")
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
	native := Native{Renderer: renderer, Font: family}
	goWorker, _, _, _ := startCanvasFixture(t, native, 3)
	tsWorker, _, _, _ := startCanvasFixture(t, Local{Executable: bin}, 3)
	parity := jamParentParity{
		goWorker: goWorker, tsWorker: tsWorker,
		evidence: os.Getenv("GOFIG_TEST_FIGJAM_PARENT_ARTIFACTS"),
	}
	for _, tc := range []struct {
		name, kind, jsx, clipboardID string
		children, text               []string
	}{
		{"sticky", "STICKY", `<Sticky name="Host" x={42} y={65} color="blue" author="Ada">Original body</Sticky>`, "2:71",
			[]string{"TEXT:Text", "TEXT:Author"}, []string{"Original body", "Ada"}},
		{"shape", "SHAPE_WITH_TEXT", `<Shape name="Host" x={42} y={65} w={176} h={136} bg="#A8DAFF">Original shape</Shape>`, "2:79",
			[]string{"TEXT:Text"}, []string{"Original shape"}},
		{"connector", "CONNECTOR", `<Connector name="Host" from={{x:0,y:0}} to={{x:355,y:185}} stroke="#757575">Original label</Connector>`, "2:82",
			[]string{"VECTOR:Line", "RECTANGLE:Label background", "TEXT:Label"}, []string{"Original label"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := append(slices.Clone(tc.children), "RECTANGLE:Unique Child")
			var reference nativeNodeInfo
			var source, sourceID, sourceSlot string
			for _, run := range []struct {
				name   string
				worker Backend
			}{{"ts", parity.tsWorker}, {"go", parity.goWorker}} {
				s, dir := parity.open(t, run.worker, run.name+"-fresh", "")
				initial, values := jamParentTool(t, s, "render", map[string]any{"jsx": tc.jsx})
				host := values["id"]
				move := jamParentRender(t, s, map[string]any{"jsx": `<Ellipse name="Move" x={420}/>`})
				before := jamParentNode(t, s, host)
				if before.Kind != tc.kind {
					t.Fatalf("原宿主 = %+v", before)
				}
				jamParentReject(t, s, "reparent_node", map[string]any{"id": move, "parent_id": host})
				jamParentAssertUnchanged(t, s, host, before)
				jamParentShot(t, s, host, dir, "before")
				if run.name == "ts" {
					var generated struct {
						Children []string `json:"children"`
					}
					if err := json.Unmarshal([]byte(initial.Text), &generated); err != nil || len(generated.Children) == 0 {
						t.Fatalf("发布版未返回原会话模板槽: %v %s", err, initial.Text)
					}
					sourceSlot = generated.Children[0]
					sourceID = host
					source = jamParentSave(t, s, dir)
					s.Close()
					s, dir = parity.open(t, run.worker, "ts-fresh-edit", "")
					host = jamParentRender(t, s, map[string]any{"jsx": tc.jsx})
				}
				child := jamParentRender(t, s, map[string]any{"parent_id": host, "jsx": figJamChildJSX})
				jamParentShot(t, s, host, dir, "after")
				path := jamParentSave(t, s, dir)
				s.Close()
				if tc.kind == "STICKY" {
					saved := jamParentReadFIG(t, path)
					hostID, _ := figcodec.ParseID(host)
					effects, err := figcodec.NewStyleResolver(saved).Effects(t.Context(), hostID)
					if err != nil || !slices.Equal(effects, []figcodec.Effect{
						{Kind: "DROP_SHADOW", BlendMode: "NORMAL", Y: 2.5, Radius: 2, Color: figcodec.Color{A: .02}, ShowBehind: true},
						{Kind: "DROP_SHADOW", BlendMode: "NORMAL", Y: 3, Radius: 5, Color: figcodec.Color{A: .04}, ShowBehind: true},
						{Kind: "DROP_SHADOW", BlendMode: "NORMAL", Y: 8, Radius: 10, Color: figcodec.Color{A: .08}, ShowBehind: true},
					}) {
						t.Fatalf("%s 新便签的三层阴影 = %+v, %v", run.name, effects, err)
					}
				}
				got := parity.reopen(t, run.name, path, host, want, tc.text)
				jamParentSameBox(t, before, got)
				if got.Children[len(got.Children)-1].ID != child {
					t.Fatalf("普通子层 GUID = %s，期望 %s", got.Children[len(got.Children)-1].ID, child)
				}
				if run.name == "ts" {
					reference = got
				} else {
					jamParentSameBox(t, reference, got)
					jamParentSameBox(t, reference.Children[len(want)-1], got.Children[len(want)-1])
					if tc.kind == "CONNECTOR" {
						doc := jamParentReadFIG(t, path)
						line, _ := figcodec.ParseID(got.Children[0].ID)
						network, err := doc.VectorNetwork(t.Context(), line)
						if err != nil || network == nil || len(network.Segments) < 5 {
							t.Fatalf("折线路径、标签断口和箭头缺失: %+v %v", network, err)
						}
					}
				}
			}

			t.Run("selected", func(t *testing.T) {
				s, dir := parity.open(t, parity.goWorker, "go-selected", source, sourceID)
				before := jamParentNode(t, s, sourceID)
				original := jamParentRecords(t, jamParentReadFIG(t, source))
				invalid := map[string]any{"parent_id": sourceID, "jsx": `<><Rectangle/><Unsupported/></>`}
				jamParentReject(t, s, "render", invalid)
				jamParentReject(t, s, "render", map[string]any{"replace_id": sourceSlot, "jsx": figJamChildJSX})
				jamParentAssertUnchanged(t, s, sourceID, before)
				rollback, _ := parity.open(t, native, "go-rollback", source, sourceID)
				view := rollback.(*nativeSession)
				revision := view.revision
				jamParentReject(t, rollback, "render", invalid)
				jamParentAssertRecords(t, original, jamParentRecords(t, view.doc), "")
				if view.revision != revision {
					t.Fatalf("失败的编辑增加了版本号: %d", view.revision)
				}
				jamParentShot(t, s, sourceID, dir, "before")
				jamParentRender(t, s, map[string]any{"parent_id": sourceID, "jsx": figJamChildJSX})
				jamParentShot(t, s, sourceID, dir, "after")
				path := jamParentSave(t, s, dir)
				s.Close()
				jamParentAssertRecords(t, original, jamParentRecords(t, jamParentReadFIG(t, path)), sourceID)
				got := parity.reopen(t, "selected", path, sourceID, want, tc.text)
				jamParentSameBox(t, before, got)

				replace, replaceDir := parity.open(t, parity.goWorker, "go-replace", source, sourceID)
				replacement := jamParentRender(t, replace, map[string]any{"replace_id": sourceID, "jsx": figJamChildJSX})
				replacedPath := jamParentSave(t, replace, replaceDir)
				doc := jamParentReadFIG(t, replacedPath)
				oldID, _ := figcodec.ParseID(sourceID)
				newID, _ := figcodec.ParseID(replacement)
				if _, found := doc.Node(oldID); found {
					t.Fatal("替换后仍存在原宿主")
				}
				node, _ := doc.Node(newID)
				if node.Kind != "RECTANGLE" || node.Transform[2] != before.X || node.Transform[5] != before.Y || len(node.Children) != 0 {
					t.Fatalf("替换没有保留位置或残留模板槽: %+v", node)
				}
				validator, _ := parity.open(t, parity.tsWorker, "go-replace-reopen-ts", replacedPath)
				gotReplacement := jamParentNode(t, validator, replacement)
				if gotReplacement.Kind != "RECTANGLE" || gotReplacement.X != before.X || gotReplacement.Y != before.Y {
					t.Fatalf("发布版重开的替换层: %+v", gotReplacement)
				}
			})

			if clipboard := os.Getenv("GOFIG_TEST_FIGJAM_CLIPBOARD"); clipboard != "" {
				t.Run("clipboard", func(t *testing.T) {
					s, dir := parity.open(t, parity.goWorker, "go-clipboard", clipboard, tc.clipboardID)
					before := jamParentNode(t, s, tc.clipboardID)
					if before.Kind != tc.kind {
						t.Fatalf("剪贴板原宿主 = %+v", before)
					}
					original := jamParentRecords(t, jamParentReadFIG(t, clipboard))
					jamParentShot(t, s, tc.clipboardID, dir, "before")
					jamParentRender(t, s, map[string]any{"parent_id": tc.clipboardID, "jsx": figJamChildJSX})
					jamParentShot(t, s, tc.clipboardID, dir, "after")
					path := jamParentSave(t, s, dir)
					s.Close()
					jamParentAssertRecords(t, original, jamParentRecords(t, jamParentReadFIG(t, path)), tc.clipboardID)
					expected, texts := want, []string(nil)
					switch tc.kind {
					case "STICKY":
						texts = []string{"Danila Poyarkov"}
					case "SHAPE_WITH_TEXT":
						expected = append([]string{"VECTOR:Shape background"}, want...)
					case "CONNECTOR":
						texts = []string{"label"}
					}
					got := parity.reopen(t, "clipboard", path, tc.clipboardID, expected, texts)
					jamParentSameBox(t, before, got)
				})
			}
		})
	}
}

type jamParentParity struct {
	goWorker, tsWorker Backend
	evidence           string
}

func (p jamParentParity) open(t *testing.T, worker Backend, label, source string, selected ...string) (Session, string) {
	t.Helper()
	dir := t.TempDir()
	if p.evidence != "" {
		base := filepath.Join(p.evidence, strings.ReplaceAll(t.Name(), "/", "-"))
		if err := os.MkdirAll(base, 0700); err != nil {
			t.Fatal(err)
		}
		var err error
		dir, err = os.MkdirTemp(base, label+"-")
		if err != nil {
			t.Fatal(err)
		}
	}
	s, _, err := worker.Open(t.Context(), Spec{InputPath: source, OutputDir: dir, RunID: label, MaxSteps: 40, SelectionIDs: selected})
	if err != nil {
		t.Fatalf("打开 %s: %v", label, err)
	}
	t.Cleanup(s.Close)
	return s, dir
}

func (p jamParentParity) reopen(t *testing.T, label, source, id string, names, texts []string) nativeNodeInfo {
	t.Helper()
	var result nativeNodeInfo
	for _, run := range []struct {
		label  string
		worker Backend
	}{{"go", p.goWorker}, {"ts", p.tsWorker}} {
		// 发布版把连接线端帽存成局部描边样式；以发布版读取自己的基准文件。
		if label == "ts" && run.label == "go" {
			continue
		}
		s, dir := p.open(t, run.worker, label+"-reopen-"+run.label, source)
		node := jamParentNode(t, s, id)
		var children []string
		for _, child := range node.Children {
			children = append(children, child.Kind+":"+child.Name)
		}
		if node.Kind != "FRAME" || !slices.Equal(children, names) {
			t.Fatalf("%s/%s 节点 %s: %s %v，期望 %v", label, run.label, id, node.Kind, children, names)
		}
		_, jsx := jamParentTool(t, s, "get_jsx", map[string]any{"id": id})
		if !strings.HasPrefix(jsx["jsx"], "<Frame ") || !strings.Contains(jsx["jsx"], "Unique Child") {
			t.Fatal(jsx)
		}
		for _, text := range texts {
			if !strings.Contains(jsx["jsx"], text) {
				t.Fatalf("%s/%s 丢失文字 %q: %s", label, run.label, text, jsx["jsx"])
			}
		}
		jamParentShot(t, s, id, dir, "reopened")
		t.Logf("%s/%s %s %+v %s", label, run.label, id, children, jsx["jsx"])
		s.Close()
		result = node
	}
	return result
}

func jamParentNode(t *testing.T, s Session, id string) nativeNodeInfo {
	t.Helper()
	reply, _ := jamParentTool(t, s, "get_node", map[string]any{"id": id, "depth": 2})
	var node nativeNodeInfo
	if err := json.Unmarshal([]byte(reply.Text), &node); err != nil {
		t.Fatal(err)
	}
	return node
}

func jamParentSameBox(t *testing.T, want, got nativeNodeInfo) {
	t.Helper()
	if [4]float32{want.X, want.Y, want.Width, want.Height} != [4]float32{got.X, got.Y, got.Width, got.Height} {
		t.Fatalf("图层 %s 几何 [%g %g %g %g]，期望 [%g %g %g %g]", got.Name, got.X, got.Y, got.Width, got.Height, want.X, want.Y, want.Width, want.Height)
	}
}

func jamParentAssertUnchanged(t *testing.T, s Session, host string, before nativeNodeInfo) {
	t.Helper()
	now := jamParentNode(t, s, host)
	jamParentSameBox(t, before, now)
	if now.Kind != before.Kind || len(now.Children) != len(before.Children) {
		t.Fatalf("拒绝操作修改了宿主: %+v", now)
	}
}

func jamParentRender(t *testing.T, s Session, args map[string]any) string {
	t.Helper()
	_, obj := jamParentTool(t, s, "render", args)
	if obj["id"] == "" {
		t.Fatal(obj)
	}
	return obj["id"]
}

func jamParentTool(t *testing.T, s Session, name string, args map[string]any) (Reply, map[string]string) {
	t.Helper()
	reply := jamParentCall(t, s, name, args)
	if reply.Error != "" {
		t.Fatalf("%s: %s", name, reply.Error)
	}
	var stringsOnly map[string]string
	if reply.Image == nil {
		var values map[string]any
		if err := json.Unmarshal([]byte(reply.Text), &values); err != nil || values["error"] != nil {
			t.Fatalf("%s: %s (%v)", name, reply.Text, err)
		}
		stringsOnly = make(map[string]string)
		for key, value := range values {
			if value, ok := value.(string); ok {
				stringsOnly[key] = value
			}
		}
	}
	return reply, stringsOnly
}

func jamParentCall(t *testing.T, s Session, name string, args map[string]any) Reply {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	reply, err := s.Do(Command{Action: "tool", Name: name, Args: jsontext.Value(raw)})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return reply
}

func jamParentReject(t *testing.T, s Session, name string, args map[string]any) {
	t.Helper()
	reply := jamParentCall(t, s, name, args)
	if reply.Error == "" && !strings.Contains(reply.Text, `"error"`) {
		t.Fatalf("%s 应被拒绝: %s", name, reply.Text)
	}
}

func jamParentShot(t *testing.T, s Session, id, dir, name string) {
	t.Helper()
	reply, _ := jamParentTool(t, s, "export_image", map[string]any{"ids": []string{id}, "format": "PNG"})
	if reply.Image == nil {
		t.Fatalf("缺少 %s 图像: %s", name, reply.Text)
	}
	raw, err := base64.StdEncoding.DecodeString(reply.Image.Base64)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".png"), raw, 0600); err != nil {
		t.Fatal(err)
	}
}

func jamParentSave(t *testing.T, s Session, dir string) string {
	t.Helper()
	for _, action := range []string{"preview", "finalize"} {
		reply, err := s.Do(Command{Action: action})
		if err != nil || reply.Error != "" {
			t.Fatalf("%s: %v / %s", action, err, reply.Error)
		}
		if action == "finalize" && reply.Output.Path != "" {
			return filepath.Join(dir, reply.Output.Path)
		}
	}
	t.Fatal("缺少输出 FIG")
	return ""
}

func jamParentReadFIG(t *testing.T, file string) *figcodec.Document {
	t.Helper()
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	archive, err := figcodec.OpenArchive(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := figcodec.OpenDocument(t.Context(), archive)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func jamParentRecords(t *testing.T, doc *figcodec.Document) map[string]map[string][]byte {
	t.Helper()
	result := make(map[string]map[string][]byte)
	for _, id := range doc.Nodes() {
		fields := make(map[string][]byte)
		if err := doc.VisitFields(t.Context(), id, func(field *kiwi.Field, raw []byte) error {
			fields[field.Name] = bytes.Clone(raw)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		result[id.String()] = fields
	}
	return result
}

func jamParentAssertRecords(t *testing.T, before, after map[string]map[string][]byte, edited string) {
	t.Helper()
	if edited == "" && len(before) != len(after) {
		t.Fatalf("拒绝后源记录数由 %d 变为 %d", len(before), len(after))
	}
	for id, fields := range before {
		if id == edited {
			continue
		}
		if len(after[id]) != len(fields) {
			t.Fatalf("未编辑的 %s 字段数由 %d 变为 %d", id, len(fields), len(after[id]))
		}
		for key, value := range fields {
			if !bytes.Equal(after[id][key], value) {
				t.Fatalf("未编辑的 %s.%s 有变更", id, key)
			}
		}
	}
}
