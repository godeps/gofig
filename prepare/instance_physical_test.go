package prepare

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/godeps/gofig/bundle"
	figcodec "github.com/godeps/gofig/codec"
)

func TestPreparedInstancePhysicalChildRecords(t *testing.T) {
	const prefix = "1742024462:"
	source, err := filepath.Abs(filepath.Join("testdata", "instance-physical-mixed.fig"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		prepare func(context.Context, string, string) (*bundle.Manifest, error)
	}{
		{name: "standard", prepare: Prepare},
		{name: "large", prepare: PrepareLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			manifest, err := tc.prepare(t.Context(), source, dir)
			if err != nil {
				t.Fatal(err)
			}
			if manifest.TotalNodes != 11 || manifest.Diagnostics.Count != 2 {
				t.Fatalf("场景节点及缺件诊断数量不符: %d / %d", manifest.TotalNodes, manifest.Diagnostics.Count)
			}
			type layer struct {
				Name        string   `json:"name"`
				ParentID    string   `json:"parentId"`
				ComponentID string   `json:"componentId"`
				ChildIDs    []string `json:"childIds"`
				X           float32  `json:"x"`
				Y           float32  `json:"y"`
			}
			nodes := make(map[string]layer)
			for _, object := range manifest.Objects {
				if object.Type != "page" {
					continue
				}
				raw, err := os.ReadFile(filepath.Join(dir, object.Path))
				if err != nil {
					t.Fatal(err)
				}
				var reader io.Reader = bytes.NewReader(raw)
				if object.Encoding == "gzip" {
					compressed, err := gzip.NewReader(reader)
					if err != nil {
						t.Fatal(err)
					}
					defer compressed.Close()
					reader = compressed
				}
				var chunk struct {
					Nodes [][2]jsontext.Value `json:"nodes"`
				}
				if err := json.UnmarshalRead(reader, &chunk); err != nil {
					t.Fatal(err)
				}
				for _, entry := range chunk.Nodes {
					var id string
					var node layer
					if err := errors.Join(json.Unmarshal(entry[0], &id), json.Unmarshal(entry[1], &node)); err != nil {
						t.Fatal(err)
					}
					nodes[id] = node
				}
			}
			for _, id := range []string{prefix + "14", prefix + "15"} {
				if _, found := nodes[id]; found {
					t.Fatalf("原始实体子层 %s 不应出现在准备包全局索引", id)
				}
			}
			for _, tc := range []struct{ owner, clone string }{{owner: "6", clone: "0:2"}, {owner: "8", clone: "0:3"}} {
				owner, child := nodes[prefix+tc.owner], nodes[tc.clone]
				if !slices.Equal(owner.ChildIDs, []string{tc.clone}) || owner.ComponentID != prefix+"3" ||
					child.ComponentID != prefix+"4" || child.ParentID != prefix+tc.owner ||
					child.Name != "Blue template" || child.X != 11 || child.Y != 13 {
					t.Fatalf("实例 %s 的组件与子层不符: %+v / %+v", tc.owner, owner, child)
				}
			}
			for _, owner := range []string{"10", "12"} {
				if node := nodes[prefix+owner]; len(node.ChildIDs) != 0 || node.ComponentID != "404:909" {
					t.Fatalf("缺少主组件的实例 %s 应保持空壳: %+v", owner, node)
				}
			}
		})
	}
}

func TestScopedPhysicalInstanceChecksSourceButOmitsRawChild(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "instance-physical-mixed.fig"))
	if err != nil {
		t.Fatal(err)
	}
	archive, err := figcodec.OpenArchive(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	doc, err := figcodec.OpenDocument(ctx, archive)
	if err != nil {
		t.Fatal(err)
	}
	id := func(local uint32) figcodec.ID { return figcodec.ID{Session: 1742024462, Local: local} }
	owner, _ := doc.Node(id(6))
	child, found := doc.Node(id(14))
	if !found || child.Kind != "RECTANGLE" || child.Parent != owner.ID || child.IsSlotContent ||
		!slices.Equal(owner.Children, []figcodec.ID{child.ID}) {
		t.Fatalf("源实体子记录及其父索引不符: %+v / %+v", owner, child)
	}
	if err := CheckCompatibilityFor(ctx, doc, owner.ID); err != nil {
		t.Fatalf("有效主组件的局部范围: %v", err)
	}
	if err := CheckCompatibilityFor(ctx, doc, child.ID); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("原始子记录不应成为原生范围: %v", err)
	}
	for _, local := range []uint32{10, 12} {
		if err := CheckCompatibilityFor(ctx, doc, id(local)); err != nil {
			t.Fatalf("仅依赖自身放置的实例应能在选区中编辑 %d: %v", local, err)
		}
	}
	readable, err := ReadableSourceLayers(ctx, doc)
	if err != nil || readable[child.ID] || readable[id(15)] || !readable[id(4)] {
		t.Fatalf("原始子记录不应加入图层读取范围: %v / %v", readable, err)
	}
}
