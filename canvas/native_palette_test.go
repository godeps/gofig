package canvas

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"reflect"
	"slices"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

type nativePaletteResult struct {
	RootID           string           `json:"rootId"`
	TotalNodes       int              `json:"totalNodes"`
	UpdatedNodes     int              `json:"updatedNodes"`
	SkippedNodes     int              `json:"skippedNodes"`
	Colors           []paletteColor   `json:"colors"`
	Mappings         []requestedColor `json:"mappings"`
	UnmatchedSources []string         `json:"unmatchedSources"`
}

func callPalette(t *testing.T, session *nativeSession, name, arguments string) nativePaletteResult {
	t.Helper()
	reply, err := session.Do(Command{Action: "tool", Name: name, Args: jsontext.Value(arguments)})
	if err != nil || reply.Error != "" {
		t.Fatalf("%s %s: %v / %s", name, arguments, err, reply.Error)
	}
	var result nativePaletteResult
	if err := json.Unmarshal([]byte(reply.Text), &result); err != nil {
		t.Fatalf("响应无效: %v", err)
	}
	return result
}

func openPaletteFixture(t *testing.T, raw []byte) *figcodec.Document {
	t.Helper()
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

func TestNativePaletteRecolorsReachableVectorAndPersists(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("../testdata/fixtures/gold-preview.fig")
	if err != nil {
		t.Fatal(err)
	}
	doc := openPaletteFixture(t, raw)
	vector := figcodec.ID{Session: 1, Local: 3468}
	page := vector
	for {
		node, ok := doc.Node(page)
		if !ok || !node.HasParent {
			t.Fatal("矢量缺少可达页面")
		}
		if node.Kind == "CANVAS" {
			break
		}
		page = node.Parent
	}
	session := &nativeSession{
		ctx: t.Context(), doc: doc, page: page, selection: []figcodec.ID{vector},
		spec: Spec{MaxSteps: 4, SelectionIDs: []string{vector.String()}},
	}
	palette := callPalette(t, session, "get_palette", `{"root_id":"1:3468"}`)
	if palette.RootID != vector.String() || palette.TotalNodes != 1 || palette.SkippedNodes != 0 ||
		len(palette.Colors) != 1 || palette.Colors[0].Hex != "#2563EB" ||
		palette.Colors[0].Strokes != 1 || palette.Colors[0].Nodes != 1 {
		t.Fatalf("矢量描边色板: %+v", palette)
	}
	before, err := doc.Strokes(t.Context(), vector)
	if err != nil || len(before) != 1 || !before[0].Bound {
		t.Fatalf("矢量描边: %+v / %v", before, err)
	}
	network, err := doc.VectorNetwork(t.Context(), vector)
	if err != nil || network == nil || len(network.Segments) == 0 {
		t.Fatalf("测试矢量缺少网络: %v", err)
	}
	changed := callPalette(t, session, "replace_colors", `{
		"root_id":"1:3468","mappings":[{"from":"#2563eb","to":"#ff0000"}]
	}`)
	if changed.UpdatedNodes != 1 || changed.SkippedNodes != 0 || len(changed.UnmatchedSources) != 0 ||
		!slices.Equal(changed.Mappings, []requestedColor{{From: "#2563EB", To: "#FF0000", Strokes: 1}}) {
		t.Fatalf("矢量替换计数: %+v", changed)
	}
	var saved bytes.Buffer
	if err := doc.Write(t.Context(), &saved); err != nil {
		t.Fatal(err)
	}
	reopened := openPaletteFixture(t, saved.Bytes())
	after, err := reopened.Strokes(t.Context(), vector)
	before[0].Color = figcodec.Color{R: 1, A: 1}
	before[0].Bound, before[0].ColorBinding = false, nil
	if err != nil || !reflect.DeepEqual(after, before) {
		t.Fatalf("重开的描边: %+v / %v，期望 %+v", after, err, before)
	}
	reopenedNetwork, err := reopened.VectorNetwork(t.Context(), vector)
	if err != nil || !reflect.DeepEqual(reopenedNetwork, network) {
		t.Fatalf("矢量网络发生变化: %v", err)
	}
}

func TestNativePaletteSelectedSubtreeRoundTrip(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	doc, err := figcodec.NewDocument(ctx, "Palette")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	add := func(parent figcodec.ID, kind string, color *figcodec.Color) figcodec.ID {
		t.Helper()
		id, err := doc.AddLayer(ctx, figcodec.LayerSpec{
			Parent: parent, Kind: kind, Bounds: figcodec.Bounds{Width: 20, Height: 20}, Solid: color,
		})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	frame := add(page, "FRAME", nil)
	edge := figcodec.Color{R: float32(128.5 / 255), A: .6}
	inside := add(frame, "RECTANGLE", &edge)
	outside := add(page, "RECTANGLE", &edge)
	blue := add(frame, "RECTANGLE", &figcodec.Color{B: 1, A: .4})
	session := &nativeSession{
		ctx: ctx, doc: doc, page: page, selection: []figcodec.ID{frame},
		spec: Spec{MaxSteps: 4, SelectionIDs: []string{frame.String()}},
	}
	for _, tool := range []string{"get_palette", "replace_colors"} {
		roots := []string{"null", `""`, `"9999:1"`}
		if tool == "replace_colors" {
			roots = append(roots, `"`+outside.String()+`"`, `"`+page.String()+`"`)
		}
		for _, root := range roots {
			input := map[string]any{"root_id": jsontext.Value(root)}
			if tool == "replace_colors" {
				input["mappings"] = []map[string]string{{"from": "#800000", "to": "#0000FF"}}
			}
			args, err := json.Marshal(input)
			if err != nil {
				t.Fatal(err)
			}
			reply, err := session.Do(Command{Action: "tool", Name: tool, Args: args})
			if err != nil || reply.Error == "" || session.revision != 0 {
				t.Fatalf("%s 接受越权或无效范围 %s: %+v / %v", tool, root, reply, err)
			}
		}
	}
	whole := callPalette(t, session, "get_palette", "{}")
	if whole.RootID != page.String() || whole.TotalNodes != 5 || whole.Colors[0].Fills != 2 {
		t.Fatalf("只读整页色板没有包含选区外已有填充: %+v", whole)
	}
	neighbor := callPalette(t, session, "get_palette", `{"root_id":"`+outside.String()+`"}`)
	if neighbor.TotalNodes != 1 || neighbor.Colors[0].Fills != 1 || session.revision != 0 {
		t.Fatalf("只读选区之外的色板不符: %+v", neighbor)
	}
	root := `"` + frame.String() + `"`
	palette := callPalette(t, session, "get_palette", `{"root_id":`+root+`}`)
	if palette.TotalNodes != 3 || len(palette.Colors) != 2 || !slices.ContainsFunc(palette.Colors, func(c paletteColor) bool {
		return c.Hex == "#800000" && c.Fills == 1 && c.Nodes == 1 && c.Examples[0].ID == inside.String()
	}) {
		t.Fatalf("调色板精度或子树范围不符: %+v", palette)
	}
	changed := callPalette(t, session, "replace_colors", `{"root_id":`+root+`,"mappings":[
		{"from":"#800000","to":"#0000ff"},
		{"from":"#0000ff","to":"#ffffff"},
		{"from":"#810000","to":"#000000"}
	]}`)
	want := []requestedColor{
		{From: "#800000", To: "#0000FF", Fills: 1},
		{From: "#0000FF", To: "#FFFFFF", Fills: 1},
		{From: "#810000", To: "#000000"},
	}
	if changed.UpdatedNodes != 2 || !slices.Equal(changed.Mappings, want) ||
		!slices.Equal(changed.UnmatchedSources, []string{"#810000"}) || session.revision != 1 {
		t.Fatalf("同时匹配或计数不符: %+v", changed)
	}
	var saved bytes.Buffer
	if err := doc.Write(ctx, &saved); err != nil {
		t.Fatal(err)
	}
	reopened := openPaletteFixture(t, saved.Bytes())
	for id, want := range map[figcodec.ID]figcodec.Color{
		inside: {B: 1, A: .6}, blue: {R: 1, G: 1, B: 1, A: .4}, outside: edge,
	} {
		paints, err := reopened.Fills(ctx, id)
		if err != nil || len(paints) != 1 || paints[0].Color != want {
			t.Fatalf("重开 %s 的填充: %+v / %v，期望 %+v", id, paints, err, want)
		}
	}
}
