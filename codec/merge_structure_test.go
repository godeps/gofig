package codec

import (
	"archive/zip"
	"bytes"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func mergeAdd(t *testing.T, d *Document, parent ID, kind, name string) ID {
	t.Helper()
	id, err := d.AddLayer(t.Context(), LayerSpec{Parent: parent, Kind: kind, Name: name, Bounds: Bounds{X: 11, Y: 29, Width: 35, Height: 40}})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func mergeDelete(t *testing.T, d *Document, id ID) {
	t.Helper()
	if err := d.Delete(t.Context(), id); err != nil {
		t.Fatal(err)
	}
}

func mergeReparent(t *testing.T, d *Document, id, parent ID) {
	t.Helper()
	if err := d.Reparent(t.Context(), id, parent); err != nil {
		t.Fatal(err)
	}
}

func scopedMergeConflict(t *testing.T, b, c, n *Archive, id ID, kind string) MergeConflict {
	t.Helper()
	var out bytes.Buffer
	opts, err := MergeArchives(t.Context(), b, c, n, nil, &out)
	if err != nil || len(opts) != 1 || opts[0].NodeID != id.String() || opts[0].Kind != kind || opts[0].Path == "" ||
		opts[0].Field == "document" || out.Len() != 0 {
		t.Fatalf("预期局部冲突 %s/%s: %+v, %v", id, kind, opts, err)
	}
	again, err := MergeArchives(t.Context(), b, c, n, nil, nil)
	if err != nil || !reflect.DeepEqual(opts, again) {
		t.Fatalf("冲突键或摘要变化: %+v, %v", again, err)
	}
	return opts[0]
}

func TestMergeArchivesDeletedSubtreeChoices(t *testing.T) {
	f := newMergeFixture(t)
	var left, right ID
	base := editMergeArchive(t, f.base, func(d *Document) {
		left = mergeAdd(t, d, f.page, "FRAME", "Left")
		right = mergeAdd(t, d, f.page, "FRAME", "Right")
	})
	for _, move := range []bool{false, true} {
		deleted := editMergeArchive(t, base, func(d *Document) {
			mergeDelete(t, d, f.frame)
			patchMergeNode(t, d, left, "name", "Left retained")
		})
		var added ID
		retained := editMergeArchive(t, base, func(d *Document) {
			if move {
				mergeReparent(t, d, f.title, right)
			}
			setMergeText(t, d, f.title, "Updated native text")
			added = mergeAdd(t, d, f.frame, "ELLIPSE", "Dependent addition")
			patchMergeNode(t, d, right, "name", "Right retained")
		})
		for _, reverse := range []bool{false, true} {
			c, n := deleted, retained
			if reverse {
				c, n = n, c
			}
			conflict := scopedMergeConflict(t, base, c, n, f.frame, "delete_subtree")
			if !strings.Contains(conflict.Base, f.title.String()) ||
				!strings.Contains(conflict.Current+conflict.Candidate, "Updated native text") {
				t.Fatalf("子树摘要缺少受影响的图层或文字: %+v", conflict)
			}
			for _, choice := range []string{"current", "candidate"} {
				result := mergeResult(t, base, c, n, map[string]string{conflict.Key: choice})
				got := mergeDoc(t, result)
				if got.nodes[left].Name != "Left retained" || got.nodes[right].Name != "Right retained" {
					t.Fatal("子树选择丢失独立编辑")
				}
				if (choice == "current") != reverse {
					for _, id := range []ID{f.frame, f.title, f.price, added} {
						if got.nodes[id] != nil {
							t.Fatalf("删除选择仍保留 %s", id)
						}
					}
				} else {
					source := mergeDoc(t, retained)
					for _, id := range []ID{f.frame, f.title, f.price, added} {
						a, b := got.nodes[id], source.nodes[id]
						if a == nil || placement(a) != placement(b) || !slices.Equal(a.Children, b.Children) ||
							!bytes.Equal(got.records[a.recordIndex], source.records[b.recordIndex]) {
							t.Fatalf("子树选择改变原生记录 %s", id)
						}
					}
				}
				assertMergeMemberBytes(t, base, result, f.image, "private/producer.bin")
			}
		}
	}
}

func TestMergeArchivesCompetingPositions(t *testing.T) {
	f := newMergeFixture(t)
	var left, right ID
	base := editMergeArchive(t, f.base, func(d *Document) {
		left = mergeAdd(t, d, f.page, "FRAME", "Left")
		right = mergeAdd(t, d, f.page, "FRAME", "Right")
	})
	for _, move := range []bool{false, true} {
		c := editMergeArchive(t, base, func(d *Document) {
			if move {
				mergeReparent(t, d, f.title, left)
			} else {
				patchMergeNode(t, d, f.title, "parentIndex", encodeParent(f.frame, "~"))
			}
			setMergeText(t, d, f.title, "New title")
		})
		n := editMergeArchive(t, base, func(d *Document) {
			if move {
				mergeReparent(t, d, f.title, right)
			} else {
				patchMergeNode(t, d, f.title, "parentIndex", encodeParent(f.frame, "~!"))
			}
			setMergeText(t, d, f.price, "New price")
		})
		conflict := scopedMergeConflict(t, base, c, n, f.title, "competing_position")
		for choice, source := range map[string]*Archive{"current": c, "candidate": n} {
			d := mergeDoc(t, mergeResult(t, base, c, n, map[string]string{conflict.Key: choice}))
			want := mergeDoc(t, source)
			node := d.nodes[f.title]
			if placement(node) != placement(want.nodes[f.title]) || node.Transform != want.nodes[f.title].Transform ||
				!slices.Equal(d.nodes[node.Parent].Children, want.nodes[node.Parent].Children) ||
				node.Text != "New title" || d.nodes[f.price].Text != "New price" {
				t.Fatalf("位置采纳丢失原生位置、顺序或独立文字: %+v", node)
			}
		}
	}
}

func TestMergeArchivesMixedHierarchyCycle(t *testing.T) {
	f := newMergeFixture(t)
	var right, leftChild, rightChild ID
	base := editMergeArchive(t, f.base, func(d *Document) {
		right = mergeAdd(t, d, f.page, "FRAME", "Right")
		leftChild = mergeAdd(t, d, f.frame, "FRAME", "Left child")
		rightChild = mergeAdd(t, d, right, "FRAME", "Right child")
	})
	c := editMergeArchive(t, base, func(d *Document) {
		mergeReparent(t, d, f.frame, rightChild)
		setMergeText(t, d, f.title, "First")
	})
	n := editMergeArchive(t, base, func(d *Document) {
		mergeReparent(t, d, right, leftChild)
		setMergeText(t, d, f.price, "Second")
	})
	conflict := scopedMergeConflict(t, base, c, n, f.frame, "interacting_hierarchy")
	for choice, source := range map[string]*Archive{"current": c, "candidate": n} {
		d := mergeDoc(t, mergeResult(t, base, c, n, map[string]string{conflict.Key: choice}))
		want := mergeDoc(t, source)
		if placement(d.nodes[right]) != placement(want.nodes[right]) || placement(d.nodes[f.frame]) != placement(want.nodes[f.frame]) ||
			d.nodes[f.title].Text != "First" || d.nodes[f.price].Text != "Second" {
			t.Fatal("混合移动产生无效层级或丢失文字")
		}
	}
}

func TestMergeArchivesLocalSymbolDeletion(t *testing.T) {
	f := newMergeFixture(t)
	var symbol, child ID
	base := editMergeArchive(t, f.base, func(d *Document) {
		symbol = mergeAdd(t, d, f.page, "FRAME", "Local symbol")
		child = mergeAdd(t, d, symbol, "RECTANGLE", "Symbol child")
		patchMergeNode(t, d, symbol, "type", "SYMBOL")
	})
	c := editMergeArchive(t, base, func(d *Document) {
		mergeDelete(t, d, symbol)
		setMergeText(t, d, f.title, "Current")
	})
	var instance ID
	n := editMergeArchive(t, base, func(d *Document) {
		instance = mergeAdd(t, d, f.frame, "RECTANGLE", "Local instance")
		patchMergeNode(t, d, instance, "type", "INSTANCE")
		patchMergeNode(t, d, instance, "symbolData", map[string]any{"symbolID": encodeID(symbol)})
		setMergeText(t, d, f.price, "Candidate")
	})
	conflict := scopedMergeConflict(t, base, c, n, symbol, "component_dependencies")
	if conflict.Field != "symbolData.symbolID" || !strings.Contains(conflict.Candidate, instance.String()) {
		t.Fatalf("依赖摘要缺少实例与原生引用字段: %+v", conflict)
	}
	for _, choice := range []string{"current", "candidate"} {
		result := mergeResult(t, base, c, n, map[string]string{conflict.Key: choice})
		d := mergeDoc(t, result)
		if d.nodes[f.title].Text != "Current" || d.nodes[f.price].Text != "Candidate" {
			t.Fatal("组件选择丢失独立文字")
		}
		if choice == "current" {
			if d.nodes[symbol] != nil || d.nodes[child] != nil || d.nodes[instance] != nil {
				t.Fatal("删除组件后的实例或子图层仍存在")
			}
		} else if d.nodes[symbol].Kind != "SYMBOL" || d.nodes[child].Parent != symbol ||
			!d.nodes[instance].HasSymbol || d.nodes[instance].MainSymbol != symbol {
			t.Fatal("本地组件引用恢复不完整")
		}
	}
}

func TestMergeArchivesAddedNativeIDs(t *testing.T) {
	f := newMergeFixture(t)
	var first, second ID
	c := editMergeArchive(t, f.base, func(d *Document) {
		first = mergeAdd(t, d, f.frame, "ELLIPSE", "Badge A")
		setMergeText(t, d, f.title, "Current")
	})
	add := func(unique bool) *Archive {
		return editMergeArchive(t, f.base, func(d *Document) {
			second = mergeAdd(t, d, f.frame, "ELLIPSE", "Badge B")
			if unique {
				id := ID{Session: 17, Local: second.Local}
				patchMergeNode(t, d, second, "guid", encodeID(id))
				second = id
			}
			setMergeText(t, d, f.price, "Candidate")
		})
	}
	n := add(true)
	d := mergeDoc(t, mergeResult(t, f.base, c, n, nil))
	children := d.nodes[f.frame].Children
	if !slices.Equal(children[len(children)-2:], []ID{first, second}) ||
		d.nodes[first].Position >= d.nodes[second].Position ||
		d.nodes[first].Name != "Badge A" || d.nodes[second].Name != "Badge B" {
		t.Fatal("独立新增图层未保留原生 ID、父级或确定的顺序")
	}
	n = add(false)
	conflict := scopedMergeConflict(t, f.base, c, n, first, "competing_add")
	for side, source := range map[string]*Archive{"current": c, "candidate": n} {
		d := mergeDoc(t, mergeResult(t, f.base, c, n, map[string]string{conflict.Key: side}))
		want := mergeDoc(t, source)
		if !bytes.Equal(d.records[d.nodes[first].recordIndex], want.records[want.nodes[first].recordIndex]) ||
			d.nodes[f.price].Text != "Candidate" || d.nodes[f.title].Text != "Current" {
			t.Fatal("新增 ID 冲突采纳未保留来源记录或独立文字")
		}
	}
}

func TestMergeArchivesGenuineStructure(t *testing.T) {
	base := openFixture(t, "gold-preview")
	d := mergeDoc(t, base)
	var leaves []ID
	for _, id := range d.order {
		if node := d.nodes[id]; node.Kind == "TEXT" && len(node.Children) == 0 {
			leaves = append(leaves, id)
		}
		if len(leaves) == 2 {
			break
		}
	}
	if len(leaves) != 2 {
		t.Fatal("真实样稿缺少文字图层")
	}
	frame := mergeAdd(t, d, d.Pages()[0], "FRAME", "Native destination")
	mergeReparent(t, d, leaves[0], frame)
	var saved bytes.Buffer
	if err := d.Write(t.Context(), &saved); err != nil {
		t.Fatal(err)
	}
	c := openMergeBytes(t, saved.Bytes())
	n := editMergeArchive(t, base, func(d *Document) {
		patchMergeNode(t, d, leaves[1], "name", "Independent native rename")
	})
	result := mergeResult(t, base, c, n, nil)
	got, source := mergeDoc(t, result), mergeDoc(t, c)
	for _, id := range []ID{leaves[0], frame} {
		a, b := got.nodes[id], source.nodes[id]
		if placement(a) != placement(b) || a.Transform != b.Transform ||
			!slices.Equal(a.Children, b.Children) || !bytes.Equal(got.records[a.recordIndex], source.records[b.recordIndex]) {
			t.Fatalf("重新打开真实样稿后的原生结构或记录改变: %s", id)
		}
	}
	if got.nodes[leaves[1]].Name != "Independent native rename" || !reflect.DeepEqual(got.blobs, source.blobs) {
		t.Fatal("真实样稿的独立编辑或 Blob 改变")
	}
	for _, member := range base.zip.File {
		if member != base.canvas {
			assertMergeMemberBytes(t, base, result, member.Name)
		}
	}
}

func TestMergeArchivesCompetingLocalSymbolReferences(t *testing.T) {
	f := newMergeFixture(t)
	var symbols [3]ID
	var instance ID
	base := editMergeArchive(t, f.base, func(d *Document) {
		for i, name := range []string{"Base symbol", "Current symbol", "Candidate symbol"} {
			symbols[i] = mergeAdd(t, d, f.page, "FRAME", name)
			patchMergeNode(t, d, symbols[i], "type", "SYMBOL")
		}
		instance = mergeAdd(t, d, f.frame, "RECTANGLE", "Local instance")
		patchMergeNode(t, d, instance, "type", "INSTANCE")
		patchMergeNode(t, d, instance, "symbolData", map[string]any{"symbolID": encodeID(symbols[0])})
	})
	reference := func(symbol, text ID, value string) *Archive {
		return editMergeArchive(t, base, func(d *Document) {
			patchMergeNode(t, d, instance, "symbolData", map[string]any{"symbolID": encodeID(symbol)})
			setMergeText(t, d, text, value)
		})
	}
	c, n := reference(symbols[1], f.title, "Current"), reference(symbols[2], f.price, "Candidate")
	conflict := scopedMergeConflict(t, base, c, n, instance, "component_dependencies")
	if conflict.Field != "symbolData.symbolID" || conflict.Base != symbols[0].String() ||
		conflict.Current != symbols[1].String() || conflict.Candidate != symbols[2].String() {
		t.Fatalf("本地组件冲突摘要未展示三个目标 ID: %+v", conflict)
	}
	for choice, index := range map[string]int{"current": 1, "candidate": 2} {
		d := mergeDoc(t, mergeResult(t, base, c, n, map[string]string{conflict.Key: choice}))
		if d.nodes[instance].MainSymbol != symbols[index] ||
			d.nodes[f.title].Text != "Current" || d.nodes[f.price].Text != "Candidate" {
			t.Fatal("组件指向或独立编辑丢失")
		}
	}
}

func patchMergeBlobs(t *testing.T, d *Document, payloads ...[]byte) {
	t.Helper()
	items := make([]any, len(payloads))
	for i, payload := range payloads {
		items[i] = map[string]any{"bytes": payload}
	}
	raw, err := d.message.Field("blobs").EncodeValue(t.Context(), items)
	if err != nil {
		t.Fatal(err)
	}
	d.canvas.Data, err = d.message.Rewrite(t.Context(), d.canvas.Data, map[string][]byte{"blobs": raw})
	if err != nil {
		t.Fatal(err)
	}
}

func TestMergeArchivesBlobIndexDependencies(t *testing.T) {
	f := newMergeFixture(t)
	genuine := mergeDoc(t, openFixture(t, "gold-preview"))
	base := editMergeArchive(t, f.base, func(d *Document) {
		patchMergeBlobs(t, d, genuine.blobs[0])
	})
	prefix := func(d *Document, appendBlob []byte) {
		patchMergeBlobs(t, d, genuine.blobs[0], appendBlob)
	}
	var vector ID
	c := editMergeArchive(t, base, func(d *Document) {
		prefix(d, genuine.blobs[1])
		vector = mergeAdd(t, d, f.frame, "RECTANGLE", "Local geometry")
		patchMergeNode(t, d, vector, "fillGeometry", []any{map[string]any{"commandsBlob": uint32(1)}})
	})
	n := editMergeArchive(t, base, func(d *Document) { setMergeText(t, d, f.price, "Retained price") })
	result := mergeResult(t, base, n, c, nil)
	d, source := mergeDoc(t, result), mergeDoc(t, c)
	if !reflect.DeepEqual(d.blobs, source.blobs) || d.nodes[f.price].Text != "Retained price" ||
		!bytes.Equal(d.records[d.nodes[vector].recordIndex], source.records[source.nodes[vector].recordIndex]) {
		t.Fatal("Blob 追加合并未保留原生索引、记录或独立文字")
	}
	n = editMergeArchive(t, base, func(d *Document) { prefix(d, genuine.blobs[2]) })
	var out bytes.Buffer
	conflicts, err := MergeArchives(t.Context(), base, c, n, nil, &out)
	if err != nil || out.Len() != 0 || len(conflicts) != 1 || conflicts[0].Kind != "blob_dependencies" ||
		conflicts[0].NodeID != vector.String() || !strings.Contains(conflicts[0].Candidate, "fillGeometry.commandsBlob → Blob 1") {
		t.Fatalf("未定位冲突的原生 Blob 索引: %+v, %v", conflicts, err)
	}
	for side, want := range map[string]*Archive{"current": c, "candidate": n} {
		got := mergeResult(t, base, c, n, map[string]string{conflicts[0].Key: side})
		if archiveMergeBytes(t, got) != archiveMergeBytes(t, want) {
			t.Fatal("冲突 Blob 索引的版本选择改变了来源字节")
		}
	}
}

func TestMergeArchivesImageHashDependency(t *testing.T) {
	f := newMergeFixture(t)
	removed := editMergeArchive(t, f.base, func(d *Document) {
		for _, id := range d.nodes[f.frame].Children {
			if d.nodes[id].Kind == "RECTANGLE" {
				mergeDelete(t, d, id)
				break
			}
		}
		setMergeText(t, d, f.title, "Current")
	})
	var raw bytes.Buffer
	writer := zip.NewWriter(&raw)
	for _, member := range removed.zip.File {
		if member.Name != f.image {
			if err := writer.Copy(member); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	current := openMergeBytes(t, raw.Bytes())
	candidate := editMergeArchive(t, f.base, func(d *Document) {
		setMergeText(t, d, f.price, "Candidate")
	})
	var out bytes.Buffer
	conflicts, err := MergeArchives(t.Context(), f.base, current, candidate, nil, &out)
	if err != nil || out.Len() != 0 || len(conflicts) != 1 || conflicts[0].Kind != "archive_metadata_or_assets" ||
		conflicts[0].NodeID == "" || !strings.Contains(conflicts[0].Candidate, "fillPaints.image.hash") ||
		!strings.Contains(conflicts[0].Candidate, strings.TrimPrefix(f.image, "images/")) {
		t.Fatalf("本地图像冲突未定位原生哈希: %+v, %v", conflicts, err)
	}
	for side, want := range map[string]*Archive{"current": current, "candidate": candidate} {
		result := mergeResult(t, f.base, current, candidate, map[string]string{conflicts[0].Key: side})
		if archiveMergeBytes(t, result) != archiveMergeBytes(t, want) {
			t.Fatal("图像冲突的版本选择改变了来源字节")
		}
	}
	broken := editMergeArchive(t, current, func(d *Document) {
		original := mergeDoc(t, f.base)
		for _, id := range original.nodes[f.frame].Children {
			if original.nodes[id].Kind == "RECTANGLE" {
				i := original.nodes[id].recordIndex
				d.records[i] = original.records[i]
				break
			}
		}
	})
	if _, err := MergeArchives(t.Context(), f.base, f.base, broken, nil, &out); err == nil || out.Len() != 0 {
		t.Fatal("已删除本地图像的引用产生了输出")
	}
}

func TestMergeArchivesCompetingSiblingOrder(t *testing.T) {
	f := newMergeFixture(t)
	c := editMergeArchive(t, f.base, func(d *Document) {
		patchMergeNode(t, d, f.title, "parentIndex", encodeParent(f.frame, "~"))
		setMergeText(t, d, f.title, "Current")
	})
	n := editMergeArchive(t, f.base, func(d *Document) {
		patchMergeNode(t, d, f.price, "parentIndex", encodeParent(f.frame, "!"))
		setMergeText(t, d, f.price, "Candidate")
	})
	conflict := scopedMergeConflict(t, f.base, c, n, f.title, "sibling_order")
	if !strings.Contains(conflict.Candidate, f.price.String()) {
		t.Fatalf("竞争顺序摘要缺少另一个图层: %+v", conflict)
	}
	for side, want := range map[string]*Archive{"current": c, "candidate": n} {
		d := mergeDoc(t, mergeResult(t, f.base, c, n, map[string]string{conflict.Key: side}))
		source := mergeDoc(t, want)
		if !slices.Equal(d.nodes[f.frame].Children, source.nodes[f.frame].Children) ||
			placement(d.nodes[f.title]) != placement(source.nodes[f.title]) ||
			placement(d.nodes[f.price]) != placement(source.nodes[f.price]) ||
			d.nodes[f.title].Text != "Current" || d.nodes[f.price].Text != "Candidate" {
			t.Fatal("兄弟顺序采纳丢失位置或文字")
		}
	}
}

func TestMergeArchivesInteractingComponentGraph(t *testing.T) {
	f := newMergeFixture(t)
	var a, b, first, second ID
	base := editMergeArchive(t, f.base, func(d *Document) {
		a = mergeAdd(t, d, f.page, "FRAME", "Symbol A")
		b = mergeAdd(t, d, f.page, "FRAME", "Symbol B")
		first = mergeAdd(t, d, a, "RECTANGLE", "Instance in A")
		second = mergeAdd(t, d, b, "RECTANGLE", "Instance in B")
		patchMergeNode(t, d, a, "type", "SYMBOL")
		patchMergeNode(t, d, b, "type", "SYMBOL")
	})
	point := func(d *Document, instance, target ID) {
		patchMergeNode(t, d, instance, "type", "INSTANCE")
		patchMergeNode(t, d, instance, "symbolData", map[string]any{"symbolID": encodeID(target)})
	}
	c := editMergeArchive(t, base, func(d *Document) { point(d, first, b) })
	n := editMergeArchive(t, base, func(d *Document) { point(d, second, a) })
	var out bytes.Buffer
	conflicts, err := MergeArchives(t.Context(), base, c, n, nil, &out)
	if err != nil || out.Len() != 0 || len(conflicts) != 1 || conflicts[0].Kind != "component_graph" ||
		conflicts[0].NodeID != second.String() || !strings.Contains(conflicts[0].Candidate, a.String()) {
		t.Fatalf("组件循环未定位原生实例与引用目标: %+v, %v", conflicts, err)
	}
	for side, want := range map[string]*Archive{"current": c, "candidate": n} {
		result := mergeResult(t, base, c, n, map[string]string{conflicts[0].Key: side})
		if archiveMergeBytes(t, result) != archiveMergeBytes(t, want) {
			t.Fatal("组件循环的版本选择改变了来源字节")
		}
	}
}

func TestMergeArchivesNativeRecordReorder(t *testing.T) {
	f := newMergeFixture(t)
	c := editMergeArchive(t, f.base, func(d *Document) {
		patchMergeNode(t, d, f.title, "parentIndex", encodeParent(f.frame, "~"))
		i, j := d.nodes[f.title].recordIndex, d.nodes[f.price].recordIndex
		d.records[i], d.records[j] = d.records[j], d.records[i]
	})
	n := editMergeArchive(t, f.base, func(d *Document) {
		setMergeText(t, d, f.price, "Retained price")
	})
	result := mergeDoc(t, mergeResult(t, f.base, c, n, nil))
	source := mergeDoc(t, c)
	if result.nodes[f.price].Text != "Retained price" || result.nodes[f.title].Position != "~" ||
		!slices.Equal(result.order, source.order) ||
		!slices.Equal(result.nodes[f.frame].Children, source.nodes[f.frame].Children) {
		t.Fatal("原生记录重排未保留图层位置、顺序或独立文字")
	}
}
