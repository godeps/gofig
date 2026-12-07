package codec

import (
	"strings"
	"testing"
)

func TestVectorFillPathStyleIDs(t *testing.T) {
	red := Paint{Kind: "SOLID", Color: Color{R: 1, A: 1}}
	for _, test := range []struct {
		name    string
		paths   []GeometryPath
		regions []VectorRegion
		wantErr string
		wantRed bool
	}{
		{name: "已声明的继承样式", paths: []GeometryPath{{Style: 2}}, regions: []VectorRegion{{styleID: 2}}},
		{name: "合并轮廓的继承样式", paths: []GeometryPath{{Style: 2}}, regions: []VectorRegion{{}, {}}},
		{name: "仅轮廓声明独立颜色", paths: []GeometryPath{{Style: 7}}, regions: []VectorRegion{{}}, wantRed: true},
		{name: "缺少轮廓但网络已声明独立颜色", paths: []GeometryPath{{Style: 7}}, regions: []VectorRegion{{styleID: 7, Paints: []Paint{red}}, {}}, wantRed: true},
		{name: "未知编号", paths: []GeometryPath{{Style: 99}}, regions: []VectorRegion{{}}, wantErr: "不存在的 styleID 99"},
		{name: "独立填充冲突", paths: []GeometryPath{{Style: 7}}, regions: []VectorRegion{{styleID: 2}}, wantErr: "与区域 styleID 2 冲突"},
		{name: "独立填充缺少对应区域", paths: []GeometryPath{{Style: 7}}, regions: []VectorRegion{{}, {}}, wantErr: "styleID 7 无法对应矢量区域"},
		{name: "共享描边", paths: []GeometryPath{{Style: 8}}, regions: []VectorRegion{{}}, wantErr: "styleID 8 引用共享描边样式"},
	} {
		t.Run(test.name, func(t *testing.T) {
			network := &VectorNetwork{Regions: test.regions, styles: map[uint32]vectorStyle{
				2: {},
				7: {fills: []Paint{red}},
				8: {vertex: VectorVertex{StrokeStyle: map[string]any{"guid": encodeID(ID{Local: 8})}}},
			}}
			err := network.ResolveFillPathStyles(test.paths)
			if test.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantErr) {
					t.Fatalf("预期诊断 %q，实际 %v", test.wantErr, err)
				}
				return
			}
			if err != nil || test.paths[0].Style != 0 {
				t.Fatalf("填充路径样式未解析: %+v / %v", test.paths, err)
			}
			region := network.Regions[0]
			if test.wantRed {
				if len(region.Paints) != 1 || region.Paints[0].Color != red.Color {
					t.Fatalf("区域缺少独立颜色: %+v", region)
				}
			} else if region.HasFillOverride() {
				t.Fatalf("继承区域被改为独立填充: %+v", region)
			}
		})
	}
}

func TestVectorRegionSharedFillAndCachedFallback(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "区域填充")
	if err != nil {
		t.Fatal(err)
	}
	blue := Color{B: 1, A: 1}
	style, err := doc.AddLayer(ctx, LayerSpec{Parent: doc.Pages()[0], Kind: "RECTANGLE", Bounds: Bounds{Width: 5, Height: 5}, Solid: &blue})
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.patchFields(ctx, doc.nodes[style], map[string]any{"styleType": "FILL"}); err != nil {
		t.Fatal(err)
	}
	red := Color{R: 1, A: 1}
	cached := []Paint{{Kind: "SOLID", Color: red}}
	resolver := NewStyleResolver(doc)
	local := VectorRegion{styleID: 7, Paints: cached, FillStyle: map[string]any{"guid": encodeID(style)}}
	paints, err := resolver.VectorRegionPaints(ctx, local)
	if err != nil || len(paints) != 1 || paints[0].Color != blue {
		t.Fatalf("本地共享样式应覆盖缓存颜色: %+v / %v", paints, err)
	}
	local.FillStyle = map[string]any{"guid": encodeID(ID{Local: 99})}
	paints, err = resolver.VectorRegionPaints(ctx, local)
	if err != nil || len(paints) != 1 || paints[0].Color != red {
		t.Fatalf("缺少样式定义时应使用随稿颜色: %+v / %v", paints, err)
	}
	paints[0].Color = blue
	if cached[0].Color != red {
		t.Fatal("解析后修改了源样式的缓存颜色")
	}
	local.Paints = nil
	if _, err := resolver.VectorRegionPaints(ctx, local); err == nil || !strings.Contains(err.Error(), "styleID 7") {
		t.Fatalf("缺少定义和缓存的样式应诊断具体编号: %v", err)
	}
	local.Paints = []Paint{}
	if paints, err := resolver.VectorRegionPaints(ctx, local); err != nil || paints == nil || len(paints) != 0 {
		t.Fatalf("显式空列表应保留: %+v / %v", paints, err)
	}
}

func TestExplicitVectorStrokeClearKeepsSourceAndLayerStroke(t *testing.T) {
	clear := map[string]any{"guid": encodeID(unsetVectorStyleGUID)}
	for _, item := range []*VectorNetwork{
		{Vertices: []VectorVertex{{StrokeStyle: clear}}}, {Segments: []VectorSegment{{StrokeStyle: clear}}}, {Regions: []VectorRegion{{StrokeStyle: clear}}},
	} {
		if !item.HasStrokeStyleReferences() || item.HasActiveStrokeStyles() {
			t.Fatal("explicit style clear lost or treated as paint")
		}
	}
	for _, active := range []map[string]any{{"guid": encodeID(ID{Local: 7})}, {"guid": encodeID(unsetVectorStyleGUID), "assetRef": map[string]any{"key": "separate"}}, {}} {
		if !activeVectorStyleReference(active) {
			t.Fatal("unknown or actual reference treated as a clear", active)
		}
	}
}

func TestDerivedVectorUsesOnlyMatchingFinalRegionOutlines(t *testing.T) {
	path := GeometryPath{Style: 0, WindingRule: "NONZERO", Commands: []byte{0}}
	edit := InstanceEdit{VectorNetwork: &VectorNetwork{Regions: []VectorRegion{{WindingRule: "NONZERO"}}}, FillGeometry: []GeometryPath{path}}
	o := InstanceOccurrence{Edits: []InstanceEdit{edit, {FillGeometry: []GeometryPath{path}}}, FillOutline: OccurrenceOutline{Paths: []GeometryPath{path}}}
	network, err := o.SavedVectorRegions()
	if err != nil || network == nil {
		t.Fatal(network, err)
	}
	network.Regions[0].WindingRule = "EVENODD"
	if edit.VectorNetwork.Regions[0].WindingRule != "NONZERO" {
		t.Fatal("renderer modified the source region")
	}
	o.FillOutline.Paths[0].Style = 1
	if _, err := o.SavedVectorRegions(); err == nil {
		t.Fatal("different final geometry reused inner region styles")
	}
	edit.FillGeometry = nil
	if _, err := edit.SavedVectorRegions(); err == nil {
		t.Fatal("placed editable data alone was treated as a saved outline")
	}
}
