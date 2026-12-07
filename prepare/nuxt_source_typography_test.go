package prepare

import (
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestNuxtTypographyAdmissionHonorsExplicitRunFaces(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "nuxtui.fig")
	id := figcodec.ID{Session: 3701, Local: 150527}
	n, ok := doc.Node(id)
	if !ok || n.FontFamily != "" || n.FontStyle != "" {
		t.Fatal("missing source code block with inherited typeface")
	}
	p, err := projectScopedScene(ctx, doc, nil, true, false, nil, id)
	if err != nil {
		t.Fatalf("Typography code block rejected: %v", err)
	}
	layer := p.nodes[id]
	if layer == nil {
		t.Fatal("source code block missing from projection")
	}
	if layer["fontFamily"] == "SF Mono" || layer["fontStyle"] == "SemiBold" {
		t.Fatal("copied a character face onto the source layer")
	}
	props, err := p.readProjectionFields(ctx, n)
	if err != nil {
		t.Fatal(err)
	}
	v, err := p.styles.Variables(ctx, p.values.index)
	if err != nil {
		t.Fatal(err)
	}
	scope, err := v.Scope(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	source, dr, err := doc.TextData(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	runs, styles, err := p.styles.NativeTextRuns(ctx, n, source, dr, scope)
	if err != nil || len(runs) < 3 {
		t.Fatalf("missing source syntax spans: %v", err)
	}
	for _, span := range runs {
		if styles[span.StyleID].Node.FontFamily != "SF Mono" {
			t.Fatal("lost syntax span typeface", span)
		}
	}
	effective, err := p.styles.BoundTextStyleBase(ctx, n, figcodec.PropertyVariableEntries(props.metadata)["FONT_STYLE"], scope)
	if err != nil || effective.FontFamily != "Inter" || effective.FontStyle != "Regular" {
		t.Fatalf("unexpected inherited face: %s %s / %v", effective.FontFamily, effective.FontStyle, err)
	}
}
