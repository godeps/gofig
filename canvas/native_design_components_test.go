package canvas

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
	"testing"
)

func TestCanvasAuthorComponentsForwardVariationAndOrder(t *testing.T) {
	ctx := t.Context()
	d, err := figcodec.NewDocument(ctx, "Library")
	if err != nil {
		t.Fatal(err)
	}
	p := d.Pages()[0]
	s := nativeSession{ctx: ctx, doc: d, page: p}
	call := func(jsx string) error {
		b, _ := json.Marshal(map[string]string{"jsx": jsx})
		_, err := s.render(jsontext.Value(b))
		return err
	}
	if err := call(`<><Section name="Stage"><Instance of="Switch" name="On" State="On" overrides={{"Round:opacity":0.5}}/><Instance of="Switch" name="Default"/></Section><ComponentSet name="Switch"><Component name="State=Off" w={120} h={30}><Rect name="Light"/></Component><Component name="State=On" w={140} h={40}><Ellipse name="Round"/></Component></ComponentSet></>`); err != nil {
		t.Fatal(err)
	}
	before := d.NodeCount()
	for _, jsx := range []string{`<><Rectangle/><Instance of="Switch" State="bad"/></>`, `<><Component name="A"><Instance of="B"/></Component><Component name="B"><Instance of="A"/></Component></>`} {
		if err := call(jsx); err == nil || d.NodeCount() != before {
			t.Fatalf("invalid render did not roll back: %v", err)
		}
	}
	var data bytes.Buffer
	if err := d.Write(ctx, &data); err != nil {
		t.Fatal(err)
	}
	a, err := figcodec.OpenArchive(bytes.NewReader(data.Bytes()), int64(data.Len()))
	if err != nil {
		t.Fatal(err)
	}
	saved, err := figcodec.OpenDocument(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	page, _ := saved.Node(p)
	if len(page.Children) != 2 {
		t.Fatal(page.Children)
	}
	stage, _ := saved.Node(page.Children[0])
	set, _ := saved.Node(page.Children[1])
	if stage.Kind != "SECTION" || !set.ComponentSet || len(set.Children) != 2 || len(stage.Children) != 2 {
		t.Fatal(stage.Kind, set.Kind)
	}
	off, _ := saved.Node(set.Children[0])
	on, _ := saved.Node(set.Children[1])
	a1, _ := saved.Node(stage.Children[0])
	a2, _ := saved.Node(stage.Children[1])
	if off.Kind != "SYMBOL" || on.Kind != "SYMBOL" || !a1.HasSymbol || a1.MainSymbol != on.ID || a1.Width != 140 || a2.MainSymbol != off.ID || a2.Width != 120 {
		t.Fatal(off.Kind, on.Kind, a1.MainSymbol, a2.MainSymbol)
	}
	var changed bool
	if err := saved.WalkInstance(ctx, a1.ID, func(o figcodec.InstanceOccurrence, children func() error) error {
		if o.Layer.Name == "Round" {
			changed = o.Layer.Opacity == 0.5
		}
		return children()
	}); err != nil || !changed {
		t.Fatalf("missing instance-only override: %v", err)
	}
	source, _ := saved.Node(on.Children[0])
	if source.Opacity != 1 {
		t.Fatal("master paint changed")
	}
	rows, err := figcodec.NewComponentDefinitionResolver(saved).Read(ctx, set)
	if err != nil || len(rows) != 1 {
		t.Fatalf("missing variant definition: %v %v", rows, err)
	}
	def := rows[0].(map[string]any)
	if def["type"] != "VARIANT" || def["name"] != "State" || figcodec.ReadComponentPropertyValue(def, "initialValue").Text == nil || *figcodec.ReadComponentPropertyValue(def, "initialValue").Text != "Off" {
		t.Fatal(def)
	}
	want, _ := figcodec.ComponentPropertyID(def["id"])
	for _, v := range []figcodec.Node{on, off} {
		found := false
		err := saved.VisitFields(ctx, v.ID, func(f *kiwi.Field, raw []byte) error {
			if f.Name != "variantPropSpecs" {
				return nil
			}
			data, err := f.DecodeValue(ctx, raw, 2048)
			if err != nil {
				return err
			}
			spec := data.([]any)[0].(map[string]any)
			got, _ := figcodec.ComponentPropertyID(spec["propDefId"])
			found = got == want
			return nil
		})
		if err != nil || !found {
			t.Fatalf("missing persisted variant spec: %v", err)
		}
	}
}
