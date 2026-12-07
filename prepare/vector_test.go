package prepare

import (
	"bytes"
	"encoding/binary"
	"encoding/json/v2"
	"maps"
	"math"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestGoldVectorKeepsArchivePrecisionAndSignedZero(t *testing.T) {
	doc := openSceneFixture(t, "gold-preview.fig")
	network, err := doc.VectorNetwork(t.Context(), figcodec.ID{Session: 1, Local: 3496})
	if err != nil || network == nil {
		t.Fatalf("缺少源矢量网络: %v", err)
	}
	if x := network.Vertices[5].X; math.Abs(x-24.498212496439617) > 1e-12 {
		t.Fatalf("源矢量归一化坐标不符: %.16f", x)
	}
	network, err = doc.VectorNetwork(t.Context(), figcodec.ID{Session: 1, Local: 3500})
	if err != nil || network == nil {
		t.Fatalf("缺少源矢量网络: %v", err)
	}
	data, err := json.Marshal(network.Segments[6].TangentEnd, preparedJSONOptions)
	if err != nil {
		t.Fatal(err)
	}
	var point map[string]any
	if err := json.Unmarshal(data, &point); err != nil {
		t.Fatal(err)
	}
	if value, ok := point["y"].(map[string]any); !ok || value["value"] != "-0" {
		t.Fatalf("未保留源负零坐标: %s", data)
	}
}

func TestPreparedVectorRegionPreservesInheritedAndEmptyFills(t *testing.T) {
	network := &figcodec.VectorNetwork{Regions: []figcodec.VectorRegion{
		{WindingRule: "NONZERO"},
		{WindingRule: "EVENODD", Paints: []figcodec.Paint{
			{Kind: "SOLID", Visible: true, Opacity: 1, Color: figcodec.Color{R: 1, A: 1}},
		}},
		{WindingRule: "NONZERO", Paints: []figcodec.Paint{}},
	}}
	layer := make(map[string]any)
	if err := (&sceneProjection{}).projectVectorNetwork(t.Context(), figcodec.ID{}, layer, network); err != nil {
		t.Fatal(err)
	}
	regions := layer["vectorNetwork"].(map[string]any)["regions"].([]map[string]any)
	if _, hasFills := regions[0]["fills"]; hasFills {
		t.Fatal("继承图层填充的区域出现了独立 fills")
	}
	fills := regions[1]["fills"].([]map[string]any)
	if len(fills) != 1 || fills[0]["color"].(map[string]float64)["r"] != 1 || regions[1]["windingRule"] != "EVENODD" {
		t.Fatalf("区域的独立颜色或填充规则改变: %+v", regions[1])
	}
	if fills, ok := regions[2]["fills"].([]map[string]any); !ok || fills == nil || len(fills) != 0 {
		t.Fatalf("显式无填充区域需要保留空列表: %+v", regions[2])
	}
}

func TestResizeInstanceVectorKeepsSavedOutlineAndScalesInheritedGeometry(t *testing.T) {
	commands := []byte{1}
	for _, value := range []float32{2, 3} {
		commands = binary.LittleEndian.AppendUint32(commands, math.Float32bits(value))
	}
	paths := projectGeometry([]figcodec.GeometryPath{{WindingRule: "EVENODD", Commands: commands}})
	vertices := []figcodec.VectorVertex{{VectorPoint: figcodec.VectorPoint{X: 2, Y: 3}}}
	segments := []figcodec.VectorSegment{{TangentStart: figcodec.VectorPoint{X: 4, Y: 5}}}
	source := map[string]any{
		"fillGeometry": paths, "strokeGeometry": paths,
		"vectorNetwork": map[string]any{"vertices": vertices, "segments": segments},
	}
	layer := maps.Clone(source)
	if _, err := resizeInstanceOutlines(t.Context(), layer, [2]float64{10, 10}, [2]float64{5, 20}, 1, nil, figcodec.InstanceEdit{
		StrokeGeometry: []figcodec.GeometryPath{{Commands: commands}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := resizePreparedNetwork(layer, [2]float64{10, 10}, [2]float64{5, 20}, nil); err != nil {
		t.Fatal(err)
	}
	check := func(key string, x, y float32) {
		t.Helper()
		path := layer[key].([]map[string]any)[0]
		data := path["commandsBlob"].(storedBinary).Bytes
		if path["windingRule"] != "EVENODD" || math.Float32frombits(binary.LittleEndian.Uint32(data[1:])) != x || math.Float32frombits(binary.LittleEndian.Uint32(data[5:])) != y {
			t.Fatalf("%s 坐标不符: %v", key, data)
		}
	}
	check("fillGeometry", 1, 6)
	check("strokeGeometry", 2, 3)
	network := layer["vectorNetwork"].(map[string]any)
	if point := network["vertices"].([]figcodec.VectorVertex)[0].VectorPoint; point.X != 1 || point.Y != 6 {
		t.Fatalf("顶点缩放不符: %+v", point)
	}
	if point := network["segments"].([]figcodec.VectorSegment)[0].TangentStart; point.X != 2 || point.Y != 10 {
		t.Fatalf("贝塞尔切线缩放不符: %+v", point)
	}
	if vertices[0].X != 2 || segments[0].TangentStart.X != 4 || math.Float32frombits(binary.LittleEndian.Uint32(commands[1:])) != 2 {
		t.Fatal("复制时修改了作为引用的原始矢量")
	}
}

func TestResizeInstanceOutlinesRoundsCoordinatesOnce(t *testing.T) {
	commands := []byte{1}
	commands = binary.LittleEndian.AppendUint32(commands, math.Float32bits(3.2))
	commands = binary.LittleEndian.AppendUint32(commands, math.Float32bits(-2.3))
	commands = append(commands, 0)
	source := projectGeometry([]figcodec.GeometryPath{{WindingRule: "EVENODD", Commands: commands}})
	original := bytes.Clone(commands)
	layer := map[string]any{"fillGeometry": source}
	size := [2]float64{3.125, 5}
	placed := resizeOutlineSize(size, [2]float64{24, 24}, [2]float64{16, 17}, [2]string{"SCALE", "SCALE"})
	outlines, err := resizeInstanceOutlines(t.Context(), layer, size, placed, 1, nil, figcodec.InstanceEdit{})
	if err != nil {
		t.Fatal(err)
	}
	check := func(layer map[string]any, x, y uint32) {
		t.Helper()
		path := layer["fillGeometry"].([]map[string]any)[0]
		blob := path["commandsBlob"].(storedBinary).Bytes
		want := binary.LittleEndian.AppendUint32([]byte{1}, x)
		want = append(binary.LittleEndian.AppendUint32(want, y), 0)
		if path["windingRule"] != "EVENODD" || !bytes.Equal(blob, want) {
			t.Fatalf("操作码为 %x，预期 %x", blob, want)
		}
	}
	// 源坐标为单精度。双精度布局比例与其相乘后，写回时才转换为单精度。
	check(layer, 0x40088889, 0xbfd08888)

	nested := maps.Clone(layer)
	factor := float64(float32(0.8))
	nestedSize := scaledOutlineSize(placed, factor)
	if _, err := resizeInstanceOutlines(t.Context(), nested, nestedSize, nestedSize, factor, outlines, figcodec.InstanceEdit{}); err != nil {
		t.Fatal(err)
	}
	// 嵌套实例从存档操作码重新计算，避免使用上一层已舍入的坐标。
	check(nested, 0x3fda740e, 0xbfa6d3a0)
	check(layer, 0x40088889, 0xbfd08888)
	if !bytes.Equal(commands, original) {
		t.Fatalf("存档操作码被修改: %x", commands)
	}
}

func TestMaterialDividerNetworkScalesItsNonzeroAxis(t *testing.T) {
	doc := openSceneFixture(t, "material3.fig")
	scene, err := newSceneProjection(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	node, _ := doc.Node(figcodec.ID{Session: 51816, Local: 5880})
	layer, err := scene.projectNode(t.Context(), node, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := resizePreparedNetwork(layer, [2]float64{320, 0}, [2]float64{360, 0}, nil); err != nil {
		t.Fatal(err)
	}
	vertices := layer["vectorNetwork"].(map[string]any)["vertices"].([]figcodec.VectorVertex)
	if vertices[1].X != 360 || vertices[1].Y != -0.5 {
		t.Fatalf("直线网络应只在宽度轴缩放: %+v", vertices[1])
	}
}

func TestPreparedVectorRegionResolvesSourceColorAndReportsMissingAlias(t *testing.T) {
	ctx := t.Context()
	doc, err := figcodec.NewDocument(ctx, "vector")
	if err != nil {
		t.Fatal(err)
	}
	set, mode, id := figcodec.ID{Local: 21}, figcodec.ID{Local: 22}, figcodec.ID{Local: 23}
	idx, err := figcodec.IndexVariables([]figcodec.VariableResource{
		{ID: set, Kind: "VARIABLE_SET", Modes: []figcodec.VariableMode{{ID: mode}}},
		{ID: id, Parent: set, Kind: "VARIABLE", ValueType: "COLOR", Values: map[figcodec.ID]figcodec.VariableValue{mode: {Type: "COLOR", Value: figcodec.Color{R: 1, A: 1}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	p := &sceneProjection{document: doc, styles: figcodec.NewStyleResolver(doc), values: &preparedVariables{index: idx}}
	paint := figcodec.Paint{Kind: "SOLID", Visible: true, Opacity: 1, Bound: true, Color: figcodec.Color{B: 1, A: 1}, ColorBinding: &figcodec.ResourceRef{GUID: &id}}
	network := &figcodec.VectorNetwork{Regions: []figcodec.VectorRegion{{WindingRule: "NONZERO", Paints: []figcodec.Paint{paint}}}}
	layer := map[string]any{}
	if err := p.projectVectorNetwork(ctx, doc.Pages()[0], layer, network); err != nil || p.nativeBlock != "" {
		t.Fatalf("%s %v", p.nativeBlock, err)
	}
	fill := layer["vectorNetwork"].(map[string]any)["regions"].([]map[string]any)[0]["fills"].([]map[string]any)[0]["color"].(map[string]float64)
	if fill["r"] != 1 || fill["b"] != 0 || network.Regions[0].Paints[0].Color.B != 1 {
		t.Fatal("effective color or original binding lost")
	}
	absent := figcodec.ID{Local: 99}
	network.Regions[0].Paints[0].ColorBinding = &figcodec.ResourceRef{GUID: &absent}
	if err := p.projectVectorNetwork(ctx, doc.Pages()[0], layer, network); err != nil || p.nativeBlock == "" {
		t.Fatalf("missing color alias accepted: %v", err)
	}
}
