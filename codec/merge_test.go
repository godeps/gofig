package codec

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
)

type mergeFixture struct {
	base                      *Archive
	page, frame, title, price ID
	image                     string
}

func newMergeFixture(t *testing.T) mergeFixture {
	t.Helper()
	ctx := t.Context()
	doc, err := NewDocument(ctx, "Catalog")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	add := func(spec LayerSpec) ID {
		t.Helper()
		id, err := doc.AddLayer(ctx, spec)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	frame := add(LayerSpec{Parent: page, Kind: "FRAME", Name: "Card"})
	title := add(LayerSpec{Parent: frame, Kind: "TEXT", Name: "Title", Text: "Coffee", FontSize: 18, FontFamily: "Inter", FontStyle: "Regular"})
	price := add(LayerSpec{Parent: frame, Kind: "TEXT", Name: "Price", Text: "$2", FontSize: 18, FontFamily: "Inter", FontStyle: "Regular"})
	source := openFixture(t, "gold-preview")
	name := source.zip.File[4].Name
	image, err := source.ReadMember(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	add(LayerSpec{Parent: frame, Kind: "RECTANGLE", Name: "Photo", Image: image})
	// 保存编辑器不解释的原生字段及其准确字节。
	patchMergeNode(t, doc, title, "description", "opaque\n编辑器数据")
	doc.assets["private/producer.bin"] = []byte{0, 0xfe, 7, 0xff}
	var file bytes.Buffer
	if err := doc.Write(ctx, &file); err != nil {
		t.Fatal(err)
	}
	return mergeFixture{openMergeBytes(t, file.Bytes()), page, frame, title, price, name}
}

func openMergeBytes(t *testing.T, raw []byte) *Archive {
	t.Helper()
	a, err := OpenArchive(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func mergeDoc(t *testing.T, a *Archive) *Document {
	t.Helper()
	d, err := OpenDocument(t.Context(), a)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func editMergeArchive(t *testing.T, archive *Archive, edit func(*Document)) *Archive {
	t.Helper()
	d := mergeDoc(t, archive)
	edit(d)
	encoded, err := d.message.Field("nodeChanges").EncodeRecords(d.records)
	if err != nil {
		t.Fatal(err)
	}
	canvas := *d.canvas
	canvas.Data, err = d.message.Rewrite(t.Context(), d.canvas.Data, map[string][]byte{"nodeChanges": encoded})
	if err != nil {
		t.Fatal(err)
	}
	layout, err := inspectMergeZIP(t.Context(), archive)
	if err != nil || layout == nil {
		t.Fatalf("读取测试归档布局: %v", err)
	}
	raw, err := layout.stage(t.Context(), archive, &canvas)
	if err != nil {
		t.Fatal(err)
	}
	result, err := OpenArchive(raw, raw.size)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func patchMergeNode(t *testing.T, d *Document, id ID, name string, value any) {
	t.Helper()
	field := d.node.Field(name)
	if field == nil {
		t.Fatalf("schema 缺少 %s", name)
	}
	raw, err := field.EncodeValue(t.Context(), value)
	if err != nil {
		t.Fatal(err)
	}
	index := d.nodes[id].recordIndex
	d.records[index], err = d.node.Rewrite(t.Context(), d.records[index], map[string][]byte{name: raw})
	if err != nil {
		t.Fatal(err)
	}
}

func setMergeText(t *testing.T, doc *Document, id ID, value string) {
	t.Helper()
	if err := doc.SetText(t.Context(), id, value); err != nil {
		t.Fatal(err)
	}
}

func mergeResult(t *testing.T, b, c, n *Archive, choices map[string]string) *Archive {
	t.Helper()
	var out bytes.Buffer
	conflicts, err := MergeArchives(t.Context(), b, c, n, choices, &out)
	if err != nil || len(conflicts) != 0 {
		t.Fatalf("合并冲突 %v，错误 %v", conflicts, err)
	}
	return openMergeBytes(t, out.Bytes())
}

func TestMergeArchivesIndependentNativeFields(t *testing.T) {
	f := newMergeFixture(t)
	current := editMergeArchive(t, f.base, func(d *Document) {
		setMergeText(t, d, f.title, "Flat white")
	})
	candidate := editMergeArchive(t, f.base, func(d *Document) {
		setMergeText(t, d, f.price, "$4")
		patchMergeNode(t, d, f.title, "opacity", float32(0.5))
	})
	if conflicts, err := MergeArchives(t.Context(), f.base, current, candidate, nil, nil); err != nil || len(conflicts) != 0 {
		t.Fatalf("仅比较: %v, %v", conflicts, err)
	}
	out := mergeResult(t, f.base, current, candidate, nil)
	base, merged := mergeDoc(t, f.base), mergeDoc(t, out)
	title, _ := merged.Node(f.title)
	price, _ := merged.Node(f.price)
	if title.Text != "Flat white" || price.Text != "$4" || title.Opacity != 0.5 || title.Parent != f.frame || !merged.Within(f.page, f.title) {
		t.Fatalf("重开后的文字或结构无效: %+v %+v", title, price)
	}
	before, err := lookupField(t.Context(), base.node, base.records[base.nodes[f.title].recordIndex], "description")
	if err != nil || len(before) == 0 {
		t.Fatal(err)
	}
	after, err := lookupField(t.Context(), merged.node, merged.records[title.recordIndex], "description")
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("不透明字段发生变化: %x -> %x (%v)", before, after, err)
	}
	for i, record := range base.records {
		if i != title.recordIndex && i != price.recordIndex && !bytes.Equal(record, merged.records[i]) {
			t.Fatalf("未修改记录 %d 的原始字节发生变化", i)
		}
	}
	assertMergeMemberBytes(t, f.base, out, f.image, "private/producer.bin")
}

func assertMergeMemberBytes(t *testing.T, base, output *Archive, names ...string) {
	t.Helper()
	for _, name := range names {
		a, b := base.members[name], output.members[name]
		if a == nil || b == nil || !reflect.DeepEqual(a.FileHeader, b.FileHeader) {
			t.Fatalf("归档成员 %s 的头部不一致", name)
		}
		left, err := a.OpenRaw()
		if err != nil {
			t.Fatal(err)
		}
		right, err := b.OpenRaw()
		if err != nil {
			t.Fatal(err)
		}
		rawLeft, err := io.ReadAll(left)
		if err != nil {
			t.Fatal(err)
		}
		rawRight, err := io.ReadAll(right)
		if err != nil || !bytes.Equal(rawLeft, rawRight) {
			t.Fatalf("归档成员 %s 的原始字节不一致: %v", name, err)
		}
	}
}

func TestMergeArchivesChoicesAndIdenticalEdits(t *testing.T) {
	f := newMergeFixture(t)
	edit := func(title, price string) *Archive {
		return editMergeArchive(t, f.base, func(d *Document) {
			setMergeText(t, d, f.title, title)
			setMergeText(t, d, f.price, price)
		})
	}
	c, n := edit("<script>\n", "$3"), edit("Latte", "$4")
	var out bytes.Buffer
	conflicts, err := MergeArchives(t.Context(), f.base, c, n, nil, &out)
	if err != nil || len(conflicts) != 2 || out.Len() != 0 {
		t.Fatalf("冲突不完整或输出非空: %v, %v", conflicts, err)
	}
	title, price := conflicts[0], conflicts[1]
	if title.NodeID != f.title.String() || title.Field != "textData" || title.Kind != "field" ||
		title.Base != `"Coffee"` || title.Current != `"\u003cscript\u003e\n"` || title.Candidate != `"Latte"` ||
		price.NodeID != f.price.String() || price.Base != `"$2"` || price.Current != `"$3"` || price.Candidate != `"$4"` {
		t.Fatalf("冲突顺序或摘要无效: %+v", conflicts)
	}
	again, err := MergeArchives(t.Context(), f.base, c, n, nil, nil)
	if err != nil || !reflect.DeepEqual(conflicts, again) {
		t.Fatalf("冲突不确定: %v, %v", again, err)
	}
	pending, err := MergeArchives(t.Context(), f.base, c, n, map[string]string{title.Key: "current"}, &out)
	if err != nil || !reflect.DeepEqual(pending, conflicts[1:]) || out.Len() != 0 {
		t.Fatalf("部分采纳处理错误: %v, %v", pending, err)
	}
	for _, cs := range []map[string]string{
		{title.Key: "base"}, {"extraneous": "current"}, {title.Key: "candidate", "stale": "current"},
	} {
		if _, err := MergeArchives(t.Context(), f.base, c, n, cs, &out); err == nil || out.Len() != 0 {
			t.Fatalf("接受了无效采纳 %v", cs)
		}
	}
	changed := edit("Mocha", "$4")
	if _, err := MergeArchives(t.Context(), f.base, c, changed, map[string]string{title.Key: "candidate"}, &out); err == nil || out.Len() != 0 {
		t.Fatal("接受了旧版本的采纳")
	}
	for _, choices := range []map[string]string{
		{title.Key: "current", price.Key: "candidate"},
		{title.Key: "candidate", price.Key: "current"},
	} {
		d := mergeDoc(t, mergeResult(t, f.base, c, n, choices))
		titles := map[string]string{"current": "<script>\n", "candidate": "Latte"}
		prices := map[string]string{"current": "$3", "candidate": "$4"}
		if d.nodes[f.title].Text != titles[choices[title.Key]] || d.nodes[f.price].Text != prices[choices[price.Key]] {
			t.Fatal("重开后没有保留采纳的值")
		}
	}
	same := edit("Latte", "$4")
	if got := mergeResult(t, f.base, n, same, nil); archiveMergeBytes(t, got) != archiveMergeBytes(t, n) {
		t.Fatal("相同修改应收敛到当前完整版本")
	}
}

func archiveMergeBytes(t *testing.T, a *Archive) string {
	t.Helper()
	raw, err := mergeReadAt(a, 0, a.size)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestMergeArchivesNormalizesRecordFieldOrder(t *testing.T) {
	f := newMergeFixture(t)
	current := editMergeArchive(t, f.base, func(d *Document) {
		setMergeText(t, d, f.title, "Latte")
		patchMergeNode(t, d, f.price, "visible", false)
	})
	candidate := editMergeArchive(t, f.base, func(d *Document) {
		setMergeText(t, d, f.title, "Latte")
		setMergeText(t, d, f.price, "$3")
		// Rewrite 先移除再追加字段，产生语义不变的不同记录顺序。
		i := d.nodes[f.title].recordIndex
		r, err := lookupField(t.Context(), d.node, d.records[i], "name")
		if err != nil {
			t.Fatal(err)
		}
		for _, raw := range [][]byte{nil, r} {
			d.records[i], err = d.node.Rewrite(t.Context(), d.records[i], map[string][]byte{"name": raw})
			if err != nil {
				t.Fatal(err)
			}
		}
	})
	d := mergeDoc(t, mergeResult(t, f.base, current, candidate, nil))
	if d.nodes[f.title].Text != "Latte" || d.nodes[f.price].Text != "$3" || d.nodes[f.price].Visible {
		t.Fatal("记录字段顺序影响了编辑收敛")
	}
}

func TestMergeArchivesIndependentStructure(t *testing.T) {
	f := newMergeFixture(t)
	candidate := editMergeArchive(t, f.base, func(d *Document) { setMergeText(t, d, f.title, "Changed descendant") })
	for _, name := range []string{"add", "move", "reorder", "delete_leaf"} {
		t.Run(name, func(t *testing.T) {
			var added ID
			current := editMergeArchive(t, f.base, func(d *Document) {
				var err error
				switch name {
				case "add":
					added, err = d.AddLayer(t.Context(), LayerSpec{Parent: f.frame, Kind: "ELLIPSE", Name: "Badge"})
				case "move":
					err = d.Reparent(t.Context(), f.title, f.page)
				case "reorder":
					patchMergeNode(t, d, f.title, "parentIndex", encodeParent(f.frame, "~"))
				case "delete_leaf":
					err = d.Delete(t.Context(), f.price)
				}
				if err != nil {
					t.Fatal(err)
				}
			})
			source := mergeDoc(t, current)
			result := mergeResult(t, f.base, current, candidate, nil)
			d := mergeDoc(t, result)
			if d.nodes[f.title].Text != "Changed descendant" || placement(d.nodes[f.title]) != placement(source.nodes[f.title]) ||
				d.nodes[f.title].Transform != source.nodes[f.title].Transform ||
				!reflect.DeepEqual(d.nodes[f.frame].Children, source.nodes[f.frame].Children) {
				t.Fatal("合并丢失文字、父级、位置或仿射变换")
			}
			if added != (ID{}) && !bytes.Equal(d.records[d.nodes[added].recordIndex], source.records[source.nodes[added].recordIndex]) {
				t.Fatal("新增图层的原生记录变化")
			}
			if name == "delete_leaf" && (d.nodes[f.price] != nil || !reflect.DeepEqual(d.records[source.nodes[f.title].recordIndex+1], source.records[source.nodes[f.title].recordIndex+1])) {
				t.Fatal("删除后的原生墓碑变化")
			}
			assertMergeMemberBytes(t, f.base, result, f.image, "private/producer.bin")
		})
	}
	invalid := editMergeArchive(t, f.base, func(d *Document) {
		patchMergeNode(t, d, f.frame, "parentIndex", encodeParent(f.title, "!"))
	})
	var out bytes.Buffer
	if _, err := MergeArchives(t.Context(), f.base, invalid, candidate, nil, &out); err == nil || out.Len() != 0 {
		t.Fatal("有循环的层级产生了输出")
	}
}

func assertMergeFallback(t *testing.T, b, c, n *Archive, reason string) {
	t.Helper()
	var out bytes.Buffer
	conflicts, err := MergeArchives(t.Context(), b, c, n, nil, &out)
	if err != nil || len(conflicts) != 1 || conflicts[0].Kind != reason || conflicts[0].Field != "document" || out.Len() != 0 {
		t.Fatalf("预期整份版本冲突 %s: %v, %v", reason, conflicts, err)
	}
	for side, want := range map[string]*Archive{"current": c, "candidate": n} {
		got := mergeResult(t, b, c, n, map[string]string{conflicts[0].Key: side})
		if archiveMergeBytes(t, got) != archiveMergeBytes(t, want) {
			t.Fatalf("完整版本 %s 字节改变", side)
		}
	}
}

func TestMergeArchivesOpaqueDependencies(t *testing.T) {
	f := newMergeFixture(t)
	current := editMergeArchive(t, f.base, func(d *Document) { setMergeText(t, d, f.title, "Current") })
	t.Run("asset", func(t *testing.T) {
		doc := mergeDoc(t, f.base)
		doc.edited = true
		doc.assets = map[string][]byte{"private/extra.bin": {0xfa, 0xfb}}
		var out bytes.Buffer
		if err := doc.Write(t.Context(), &out); err != nil {
			t.Fatal(err)
		}
		assertMergeFallback(t, f.base, current, openMergeBytes(t, out.Bytes()), "archive_metadata_or_assets")
	})
	t.Run("competing_blob_append", func(t *testing.T) {
		first := editMergeArchive(t, current, func(d *Document) {
			patchMergeBlobs(t, d, []byte{42, 0, 255})
		})
		candidate := editMergeArchive(t, f.base, func(d *Document) {
			patchMergeBlobs(t, d, []byte{43, 0, 255})
		})
		assertMergeFallback(t, f.base, first, candidate, "blob_dependencies")
	})
	t.Run("canvas_version", func(t *testing.T) {
		candidate := editMergeArchive(t, f.base, func(d *Document) { d.canvas.Version++ })
		assertMergeFallback(t, f.base, current, candidate, "canvas_format")
	})
	t.Run("extra_chunk", func(t *testing.T) {
		candidate := editMergeArchive(t, f.base, func(d *Document) { d.canvas.extraChunks = [][]byte{{1, 0, 255}} })
		assertMergeFallback(t, f.base, current, candidate, "opaque_canvas_chunks")
	})
	t.Run("component_reference", func(t *testing.T) {
		candidate := editMergeArchive(t, f.base, func(d *Document) {
			patchMergeNode(t, d, f.title, "symbolData", map[string]any{"symbolID": encodeID(ID{Session: 9, Local: 7})})
		})
		assertMergeFallback(t, f.base, current, candidate, "component_dependencies")
	})
}

func TestMergeArchivesGenuineSavedFIG(t *testing.T) {
	base := openFixture(t, "gold-preview")
	before := mergeDoc(t, base)
	var leaves []ID
	for _, id := range before.Nodes() {
		if node := before.nodes[id]; node.Kind == "TEXT" && len(node.Children) == 0 {
			leaves = append(leaves, id)
		}
		if len(leaves) == 2 {
			break
		}
	}
	if len(leaves) != 2 || len(before.blobs) == 0 {
		t.Fatal("原生样稿缺少文字或 Blob")
	}
	rename := func(id ID, name string) *Archive {
		t.Helper()
		d := mergeDoc(t, base)
		if err := d.Rename(t.Context(), id, name); err != nil {
			t.Fatal(err)
		}
		var saved bytes.Buffer
		if err := d.Write(t.Context(), &saved); err != nil {
			t.Fatal(err)
		}
		return openMergeBytes(t, saved.Bytes())
	}
	out := mergeResult(t, base, rename(leaves[0], "First native edit"), rename(leaves[1], "Second native edit"), nil)
	d := mergeDoc(t, out)
	if !reflect.DeepEqual(before.Pages(), d.Pages()) || !reflect.DeepEqual(before.blobs, d.blobs) {
		t.Fatal("真实样稿页面或 Blob 数据改变")
	}
	for i, id := range leaves {
		node := d.nodes[id]
		if node.Name != []string{"First native edit", "Second native edit"}[i] || node.Parent != before.nodes[id].Parent ||
			node.Text != before.nodes[id].Text || !node.HasParent {
			t.Fatalf("重开真实样稿后的图层无效: %+v", node)
		}
	}
	var members []string
	for name := range base.members {
		if name != base.canvas.Name {
			members = append(members, name)
		}
	}
	assertMergeMemberBytes(t, base, out, members...)
	if base.canvas.Comment != out.canvas.Comment || !bytes.Equal(base.canvas.Extra, out.canvas.Extra) {
		t.Fatal("真实样稿的画布成员元数据改变")
	}
}

func TestMergeArchivesGuardsInputAndContext(t *testing.T) {
	f := newMergeFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var out bytes.Buffer
	if _, err := MergeArchives(ctx, f.base, f.base, f.base, nil, &out); !errors.Is(err, context.Canceled) || out.Len() != 0 {
		t.Fatalf("未遵守已取消的上下文: %v", err)
	}
	if _, err := MergeArchives(t.Context(), nil, f.base, f.base, nil, &out); err == nil || out.Len() != 0 {
		t.Fatal("接受空输入")
	}
	raw := []byte(archiveMergeBytes(t, f.base))
	offset, err := f.base.members["private/producer.bin"].DataOffset()
	if err != nil {
		t.Fatal(err)
	}
	raw[offset] ^= 0xff
	if _, err := MergeArchives(t.Context(), f.base, f.base, openMergeBytes(t, raw), nil, &out); err == nil || out.Len() != 0 {
		t.Fatal("接受未通过 CRC 校验的归档成员")
	}
}

func TestMergeArchivesOpaqueZIPMetadata(t *testing.T) {
	f := newMergeFixture(t)
	var data bytes.Buffer
	w := zip.NewWriter(&data)
	if err := w.SetComment("完整归档元数据"); err != nil {
		t.Fatal(err)
	}
	for _, member := range f.base.zip.File {
		header := member.FileHeader
		if member == f.base.canvas {
			header.Extra = append(bytes.Clone(header.Extra), 0x77, 0x77, 2, 0, 9, 8)
		}
		raw, err := member.OpenRaw()
		if err != nil {
			t.Fatal(err)
		}
		target, err := w.CreateRaw(&header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.Copy(target, raw); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	c := openMergeBytes(t, data.Bytes())
	n := editMergeArchive(t, f.base, func(d *Document) { setMergeText(t, d, f.title, "Candidate") })
	assertMergeFallback(t, f.base, c, n, "archive_metadata_or_assets")
}

func TestMergeValueSummaryBounds(t *testing.T) {
	f := newMergeFixture(t)
	doc := mergeDoc(t, f.base)
	field := doc.node.Field("name")
	raw, err := field.EncodeValue(t.Context(), strings.Repeat("\u202E&<长期", 200))
	if err != nil {
		t.Fatal(err)
	}
	value := mergeValueSummary(t.Context(), field, raw)
	if len(value) > 600 || strings.ContainsAny(value, "\u202E&<") || !strings.HasSuffix(value, "…") {
		t.Fatalf("界面摘要含不安全或过量内容: %q", value)
	}
}

func TestMergeArchivesBareAndDeflatedCanvases(t *testing.T) {
	f := newMergeFixture(t)
	for _, name := range []string{"bare", "deflated_zip"} {
		t.Run(name, func(t *testing.T) {
			raw, err := f.base.ReadMember(t.Context(), f.base.canvas.Name)
			if err != nil {
				t.Fatal(err)
			}
			var buf bytes.Buffer
			if name == "bare" {
				buf.Write(raw)
			} else {
				w := zip.NewWriter(&buf)
				if err := w.SetComment("源文件备注"); err != nil {
					t.Fatal(err)
				}
				add := func(h *zip.FileHeader, payload []byte) {
					t.Helper()
					writer, err := w.CreateHeader(h)
					if err != nil {
						t.Fatal(err)
					}
					if _, err := writer.Write(payload); err != nil {
						t.Fatal(err)
					}
				}
				add(&zip.FileHeader{Name: "first.dat", Method: zip.Deflate}, []byte("first"))
				add(&zip.FileHeader{Name: "canvas.fig", Method: zip.Deflate, Comment: "画布备注"}, raw)
				add(&zip.FileHeader{Name: "last.dat", Method: zip.Deflate}, []byte("last"))
				if err := w.Close(); err != nil {
					t.Fatal(err)
				}
			}
			base := openMergeBytes(t, buf.Bytes())
			current := editMergeArchive(t, base, func(d *Document) { setMergeText(t, d, f.title, "Cappuccino") })
			candidate := editMergeArchive(t, base, func(d *Document) { setMergeText(t, d, f.price, "$5.75") })
			result := mergeResult(t, base, current, candidate, nil)
			d := mergeDoc(t, result)
			if d.nodes[f.title].Text != "Cappuccino" || d.nodes[f.price].Text != "$5.75" {
				t.Fatal("重开的画布未包含两个编辑")
			}
			if name == "bare" && result.zip != nil {
				t.Fatal("裸画布被改变为归档")
			}
			if name == "deflated_zip" {
				if result.zip == nil || result.zip.Comment != base.zip.Comment || result.canvas.Comment != base.canvas.Comment || result.canvas.Method != zip.Deflate {
					t.Fatal("归档或画布的元数据改变")
				}
				assertMergeMemberBytes(t, base, result, "first.dat", "last.dat")
			}
		})
	}
}

func TestMergeArchivesRejectsBrokenLocalDependencies(t *testing.T) {
	f := newMergeFixture(t)
	for _, tc := range []struct {
		name string
		edit func(*Document)
	}{
		{"orphan", func(d *Document) {
			patchMergeNode(t, d, f.title, "parentIndex", encodeParent(ID{Session: 99, Local: 99}, "!"))
		}},
		{"missing_blob", func(d *Document) {
			patchMergeNode(t, d, f.title, "fillGeometry", []any{map[string]any{"commandsBlob": uint32(99)}})
		}},
		{"missing_local_symbol", func(d *Document) {
			patchMergeNode(t, d, f.title, "symbolData", map[string]any{"symbolID": encodeID(f.price)})
			i := d.nodes[f.price].recordIndex
			d.records = append(d.records[:i], d.records[i+1:]...)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			broken := editMergeArchive(t, f.base, tc.edit)
			var output bytes.Buffer
			if _, err := MergeArchives(t.Context(), f.base, f.base, broken, nil, &output); err == nil || output.Len() != 0 {
				t.Fatalf("无效的本地依赖产生输出: %s", tc.name)
			}
		})
	}
}
