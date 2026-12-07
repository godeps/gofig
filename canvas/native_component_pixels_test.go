//go:build gofig_native && cgo

package canvas

import (
	"bytes"
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"image/png"
	"os"
	"reflect"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
	figpreview "github.com/godeps/gofig/preview"
	figrender "github.com/godeps/gofig/render"
)

func TestNativeComponentSelectionPixels(t *testing.T) {
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		t.Skip("设置 GOFIG_TEST_FONT 以验证原生画布")
	}
	renderer, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	defer renderer.Close()

	testNativeComponentSelection(t, Native{Renderer: renderer, Font: "DejaVu Sans"},
		func(t *testing.T, session *nativeSession, id, sibling string, public bool,
			frame func(*nativeSession, figcodec.ID) figrender.Frame) (func(), func(*nativeSession)) {
			export := func(s *nativeSession, id string) []byte {
				t.Helper()
				if !public {
					source, _ := figcodec.ParseID(id)
					data, err := renderer.PNG(t.Context(), frame(s, source))
					if err != nil {
						t.Fatal(err)
					}
					return data
				}
				result, err := s.Do(Command{Action: "tool", Name: "export_image",
					Args: jsontext.Value(fmt.Sprintf(`{"ids":[%q],"scale":4}`, id))})
				if err != nil || result.Error != "" || result.Image == nil || result.Image.MIME != "image/png" {
					t.Fatalf("选区没有输出 PNG: %v %s", err, result.Error)
				}
				data, err := base64.StdEncoding.DecodeString(result.Image.Base64)
				if err != nil {
					t.Fatal(err)
				}
				return data
			}
			before := export(session, id)
			if sibling != "" && bytes.Equal(before, export(session, sibling)) {
				t.Fatal("Skia 未绘出不同的替换图标")
			}
			var after []byte
			return func() {
					t.Helper()
					after = export(session, id)
					first, err := png.Decode(bytes.NewReader(before))
					if err != nil {
						t.Fatal(err)
					}
					second, err := png.Decode(bytes.NewReader(after))
					if err != nil {
						t.Fatal(err)
					}
					if first.Bounds() != second.Bounds() {
						t.Fatalf("移动和透明度修改改变了选区尺寸: %s / %s", first.Bounds(), second.Bounds())
					}
					var changed int
					for y := 0; y < first.Bounds().Dy(); y++ {
						for x := 0; x < first.Bounds().Dx(); x++ {
							r, g, b, alpha := first.At(x, y).RGBA()
							ar, ag, ab, afterAlpha := second.At(x, y).RGBA()
							// Public PNG export has a transparent backdrop. Its selected ink keeps
							// its color and halves its coverage. The internal review frame is white.
							if public && alpha > 0x8000 && afterAlpha >= alpha/2-0x101 && afterAlpha <= alpha/2+0x101 ||
								!public && ar > r+0x2000 && ag > g && ab > b && ar < 0xf000 {
								changed++
							}
						}
					}
					if changed < 20 {
						t.Fatalf("Skia 未绘出可识别的实例路径或修改后的透明度，仅 %d 个像素改变", changed)
					}
				}, func(reopened *nativeSession) {
					t.Helper()
					if !bytes.Equal(after, export(reopened, id)) {
						t.Fatal("重开后 Skia 输出改变")
					}
				}
		})
}

func TestNativeRealComponentPropertyPixels(t *testing.T) {
	for _, sample := range []struct{ fixture, anchor, instance string }{
		{"gold-preview.fig", "1:1687", ""},
		{"gold-preview.fig", "1:1687", "1:1598"},
		{"material3.fig", "50731:12313", ""},
	} {
		name := sample.fixture
		if sample.instance != "" {
			name += "/" + sample.instance
		}
		t.Run(name, func(t *testing.T) {
			session, _ := openStrokeSession(t, sample.fixture, sample.anchor)
			instances := session.doc.Nodes()
			if sample.instance != "" {
				id, err := figcodec.ParseID(sample.instance)
				if err != nil {
					t.Fatal(err)
				}
				instances = []figcodec.ID{id}
			}
			id, source, property, view, edited := editRealComponentPropertyPixels(t, session, instances)
			writtenSource := componentRecordFields(t, session.doc, source.String())
			reopenStrokeSession(t, session)
			reopened, err := componentPropertyPNG(t, session, id, view)
			if err != nil || !bytes.Equal(reopened, edited) {
				t.Fatalf("实例 %s 的属性 %s 保存重开后像素改变: %v", id, property, err)
			}
			if !reflect.DeepEqual(writtenSource, componentRecordFields(t, session.doc, source.String())) {
				t.Fatalf("保存重开改变了源图层 %s", source)
			}
			t.Logf("实例 %s 的属性 %s，源图层 %s，编辑后像素改变且重开一致", id, property, source)
		})
	}
}

type realPropertyTarget struct {
	source, property figcodec.ID
	field            string
}

func editRealComponentPropertyPixels(t *testing.T, session *nativeSession, instances []figcodec.ID) (
	id, source, property figcodec.ID, view figpreview.Viewport, edited []byte,
) {
	t.Helper()
	ctx := t.Context()
	samePixels := errors.New("属性未改变可见像素")
	byMaster := make(map[figcodec.ID][]realPropertyTarget)
	var last error
	attempts := 0
	for _, id := range instances {
		node, _ := session.doc.Node(id)
		if node.Kind != "INSTANCE" || node.Internal || node.Locked || !node.Visible ||
			!session.doc.Within(session.page, id) {
			continue
		}
		targets, found := byMaster[node.MainSymbol]
		if !found {
			targets = realPropertyTargets(t, session.doc, node.MainSymbol)
			byMaster[node.MainSymbol] = targets
		}
		if len(targets) == 0 {
			continue
		}
		bounds, found, err := session.exportBounds([]figcodec.ID{id})
		if err != nil {
			last = err
			continue
		}
		if !found {
			continue
		}
		view := figpreview.Viewport{Bounds: bounds, Width: 256, Height: 128}
		before, err := componentPropertyPNG(t, session, id, view)
		if err != nil {
			last = err
			continue
		}
		for _, target := range targets {
			var next any
			err := session.doc.WalkInstance(ctx, id, func(o figcodec.InstanceOccurrence, children func() error) error {
				if o.Path == id.String()+"/"+target.source.String() {
					if target.field == "VISIBLE" {
						next = !o.Layer.Visible
					} else if o.Layer.Visible {
						next = "MW"
						if o.Layer.Text == "MW" {
							next = "ii"
						}
					}
				}
				return children()
			})
			if err != nil || next == nil {
				continue
			}
			attempts++
			if attempts > 24 {
				t.Fatalf("原稿的前 24 个可预览实例属性无法通过像素编辑: %v", last)
			}
			sourceBefore := componentRecordFields(t, session.doc, target.source.String())
			args, err := json.Marshal(map[string]any{"id": id.String(), "property_id": target.property.String(), "value": next})
			if err != nil {
				t.Fatal(err)
			}
			err = session.doc.Edit(func(doc *figcodec.Document) error {
				trial := *session
				trial.doc, trial.selection = doc, []figcodec.ID{id}
				if _, err := trial.setComponentProperty(args); err != nil {
					return err
				}
				edited, err = componentPropertyPNG(t, &trial, id, view)
				if err != nil {
					return err
				}
				if bytes.Equal(before, edited) {
					return samePixels
				}
				return nil
			})
			if err != nil {
				last = err
				continue
			}
			if !reflect.DeepEqual(sourceBefore, componentRecordFields(t, session.doc, target.source.String())) {
				t.Fatalf("写入实例 %s 时修改了源图层 %s", id, target.source)
			}
			return id, target.source, target.property, view, edited
		}
	}
	t.Fatalf("原稿没有找到可编辑并产生像素变化的实例属性: %v", last)
	return
}

func realPropertyTargets(t *testing.T, doc *figcodec.Document, master figcodec.ID) []realPropertyTarget {
	t.Helper()
	definition, found := doc.Node(master)
	if !found || definition.Kind != "SYMBOL" {
		return nil
	}
	pending := definition.Children
	var targets []realPropertyTarget
	for len(pending) > 0 {
		id := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		node, found := doc.Node(id)
		if !found {
			continue
		}
		if node.Kind != "INSTANCE" {
			pending = append(pending, node.Children...)
		}
		err := doc.VisitFields(t.Context(), id, func(field *kiwi.Field, raw []byte) error {
			if field.Name != "parameterConsumptionMap" {
				return nil
			}
			value, err := field.DecodeValue(t.Context(), raw, 65_536)
			parameters, _ := value.(map[string]any)
			for _, ref := range figcodec.ComponentPropertyReferences(parameters) {
				if ref.Field == "VISIBLE" && (node.LayoutAbsolute || !realPropertyParentFlows(doc, node)) ||
					ref.Field == "TEXT_DATA" && node.Kind == "TEXT" && node.TextFormat.AutoResize == "NONE" {
					targets = append(targets, realPropertyTarget{source: id, property: ref.ID, field: ref.Field})
				}
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return targets
}

func realPropertyParentFlows(doc *figcodec.Document, node figcodec.Node) bool {
	parent, _ := doc.Node(node.Parent)
	return parent.Stack.Direction != "" && parent.Stack.Direction != "NONE"
}

func componentPropertyPNG(t *testing.T, session *nativeSession, id figcodec.ID, view figpreview.Viewport) ([]byte, error) {
	frame, err := figpreview.Frame(t.Context(), session.doc, id, view)
	if err != nil {
		return nil, err
	}
	return session.backend.Renderer.PNG(t.Context(), frame)
}
