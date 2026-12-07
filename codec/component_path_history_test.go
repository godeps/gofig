package codec

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"testing"

	"github.com/godeps/gofig/codec/kiwi"
)

func TestMaterialHistoricalIconOverridesSaveAndReopen(t *testing.T) {
	ctx := t.Context()
	source := openFixture(t, "material3")
	cases := []struct {
		owner, symbol, leaf ID
	}{
		{ID{58710, 12853}, ID{54616, 25431}, ID{54616, 25432}},
		{ID{53211, 27577}, ID{54616, 25405}, ID{54616, 25406}},
		{ID{52977, 33950}, ID{54616, 25397}, ID{54616, 25398}},
	}
	active := ID{58665, 37349}
	archivedName := "57994:10133/57994:9720"
	check := func(t *testing.T, doc *Document) {
		t.Helper()
		for _, c := range cases {
			raw, err := doc.InstanceGeometry(ctx, c.owner)
			if err != nil {
				t.Fatal(err)
			}
			resolved, err := doc.ResolveInstanceEdits(ctx, raw)
			activeLeaf := InstancePathKey([]ID{active, c.leaf})
			if err != nil || !slices.Equal(resolved.UnmatchedHistoricalOverrides, []string{archivedName, archivedName + "/" + c.leaf.String()}) ||
				!slices.Equal(resolved.UnmatchedAssignments, []string{"57994:10133"}) ||
				resolved.ReplacementAt(active.String()) != c.symbol || len(resolved.Overrides) != 3 || len(resolved.Derived) != 3 {
				t.Fatalf("实例 %s 未保持活动覆盖、派生数据或历史诊断：%v / %+v", c.owner, err, resolved)
			}
			visited := 0
			activeSeen, leafSeen := false, false
			err = doc.WalkInstance(ctx, c.owner, func(o InstanceOccurrence, children func() error) error {
				visited++
				_, relative, _ := strings.Cut(o.Path, "/")
				if relative == active.String() {
					activeSeen = true
					if o.Layer.Name != "Icon" || o.Definition != c.symbol {
						t.Fatalf("实例 %s 的活动图标选择或名称错误：%s / %s", c.owner, o.Definition, o.Layer.Name)
					}
				}
				if relative == activeLeaf {
					leafSeen = true
					var valid bool
					for _, edit := range o.Edits {
						if edit.OverrideLevel == nil {
							continue
						}
						if *edit.OverrideLevel != 1 {
							t.Fatalf("旧覆盖重新绑定到活动图标：%s", o.Path)
						}
						if style, ok := ComponentPropertyID(edit.FillStyle["guid"]); ok {
							valid = style == (ID{53699, 35862}) && edit.Typography["fontSize"] == float32(24)
						}
					}
					if !valid {
						t.Fatalf("实例 %s 的活动叶覆盖丢失", c.owner)
					}
				}
				return children()
			})
			if err != nil || visited != 5 || !activeSeen || !leafSeen {
				t.Fatalf("实例 %s 展开了 %d 个图层：%v", c.owner, visited, err)
			}
		}
	}
	saved := []struct {
		owner                                  ID
		path                                   string
		x                                      float32
		index                                  int
		payload, sourcePayload, derivedPayload [32]byte
	}{
		{owner: ID{52977, 33955}, path: "58665:37349/54616:25410", x: 11},
		{owner: ID{56576, 15669}, path: "58665:37349/54616:25402", x: 13},
	}
	var editedIndices []int
	var recordDigest [32]byte
	var doc *Document
	if !t.Run("原件诊断与编辑", func(t *testing.T) {
		var err error
		doc, err = OpenDocument(ctx, source)
		if err != nil {
			t.Fatal(err)
		}
		check(t, doc)
		checkMaterialRemainingHistoricalPaths(t, doc, false)
		checkMaterialHistoricalOverrideRejections(t, doc, cases[0].owner, active, cases[0].leaf)
		for i := range saved {
			instance := &saved[i]
			instance.index = doc.nodes[instance.owner].recordIndex
			editedIndices = append(editedIndices, instance.index)
			instance.sourcePayload = materialInstanceSourceEvidence(t, doc, instance.owner)
			instance.derivedPayload = materialDerivedEvidence(t, doc, instance.owner, instance.path)
		}
		recordDigest = materialRecordDigest(doc, editedIndices...)
		for i := range saved {
			instance := &saved[i]
			leafPath := instance.owner.String() + "/" + instance.path
			if _, err := doc.SetInstanceChildGeometry(ctx, leafPath, GeometryChange{X: &instance.x}); err != nil {
				t.Fatal(err)
			}
			instance.payload = sha256.Sum256(doc.records[instance.index])
			if materialInstanceSourceEvidence(t, doc, instance.owner) != instance.sourcePayload ||
				materialDerivedEvidence(t, doc, instance.owner, instance.path) != instance.derivedPayload {
				t.Fatalf("编辑改变了实例 %s 的原始覆盖或其他派生字段", instance.owner)
			}
		}
		if materialRecordDigest(doc, editedIndices...) != recordDigest {
			t.Fatal("编辑改变了其他源记录")
		}
	}) || doc == nil {
		return
	}
	t.Run("完整保存重开", func(t *testing.T) {
		file, err := os.Create(filepath.Join(t.TempDir(), "material-roundtrip.fig"))
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		debug.FreeOSMemory()
		t.Log("真实放置编辑已生效，写出完整 FIG")
		if err := doc.Write(ctx, file); err != nil {
			t.Fatal(err)
		}
		doc = nil
		debug.FreeOSMemory()
		info, err := file.Stat()
		if err != nil {
			t.Fatal(err)
		}
		resaved, err := OpenArchive(file, info.Size())
		if err != nil {
			t.Fatal(err)
		}
		assertMaterialArchiveResources(t, source, resaved)
		reopened, err := OpenDocument(ctx, resaved)
		if err != nil {
			t.Fatal(err)
		}
		if materialRecordDigest(reopened, editedIndices...) != recordDigest {
			t.Fatal("保存改变了未编辑的源记录")
		}
		for _, instance := range saved {
			if sha256.Sum256(reopened.records[instance.index]) != instance.payload ||
				materialInstanceSourceEvidence(t, reopened, instance.owner) != instance.sourcePayload ||
				materialDerivedEvidence(t, reopened, instance.owner, instance.path) != instance.derivedPayload {
				t.Fatalf("保存改变了实例 %s 的原始组件、覆盖或派生记录", instance.owner)
			}
		}
		check(t, reopened)
		checkMaterialRemainingHistoricalPaths(t, reopened, true)
	})
}

func checkMaterialRemainingHistoricalPaths(t *testing.T, doc *Document, edited bool) {
	t.Helper()
	ctx := t.Context()
	for _, c := range []struct {
		owner           ID
		reason          string
		sourceComponent ID
		paths           []string
		leaves          []string
	}{
		{ID{52977, 33955}, "detached-assignment", ID{57994, 9718},
			[]string{"property:57994:10133/57994:9720", "assignment:57994:10133", "property:57994:10133/57994:9720/54616:25432"},
			[]string{"58665:37349/54616:25410"}},
		{ID{53198, 27849}, "foreign-instance", ID{51525, 5218},
			[]string{"property:53211:27574/51525:5221/54616:25400", "property:53211:27577/51525:5221/54616:25406"},
			[]string{"53211:27574/58665:37236/54616:25400", "53211:27577/58665:37349/54616:25406"}},
		{ID{52798, 25002}, "detached-assignment", ID{57994, 9718},
			[]string{"property:57994:10133/57994:9720", "assignment:57994:10133", "property:57994:10133/57994:9720/54616:25440"},
			[]string{"58665:37349/54616:25440"}},
		{ID{52977, 34018}, "detached-assignment", ID{57994, 9718},
			[]string{"property:57994:10133/57994:9720", "assignment:57994:10133", "property:57994:10133/57994:9720/54616:25400"},
			[]string{"58665:37349/54616:25400"}},
		{ID{52112, 27108}, "replaced-component", ID{51816, 5870},
			[]string{"property:51964:62996/51964:63580/51816:5871", "property:51964:62997/51964:63580/51816:5871",
				"derived:51964:62996/51964:63580/51816:5871", "derived:51964:62997/51964:63580/51816:5871"},
			[]string{"51964:62996/51964:63580/51816:5861", "51964:62997/51964:63580/51816:5861"}},
		{ID{52798, 24680}, "detached-assignment", ID{57994, 9718},
			[]string{"property:57994:10133/57994:9720", "assignment:57994:10133", "property:57994:10133/57994:9720/54616:25504"},
			[]string{"58665:37349/54616:25504"}},
		{ID{56576, 15669}, "detached-assignment", ID{57994, 9718},
			[]string{"assignment:57994:10133", "property:57994:10133/57994:9720", "property:57994:10133/57994:9720/54616:25402"},
			[]string{"58665:37349/54616:25402"}},
		{ID{58289, 20298}, "detached-assignment", ID{57994, 851},
			[]string{"assignment:57994:2265", "property:57994:2265/57994:853", "property:57994:2265/57994:853/58288:33496"},
			[]string{"58650:8823/58288:33496"}},
		{ID{58468, 10284}, "detached-assignment", ID{58027, 76212},
			[]string{"assignment:58027:76200", "property:58027:76200/58027:76214", "property:58027:76200/58027:76214/58031:80725"},
			[]string{"58694:35561/58031:80725"}},
		{ID{50785, 11446}, "missing-target", ID{},
			[]string{"property:50783:11414"}, []string{"54208:34798"}},
		{ID{58665, 41013}, "missing-target", ID{},
			[]string{"property:45109:1006"}, []string{"54616:25410"}},
		{ID{51954, 18211}, "missing-target", ID{},
			[]string{"property:51954:18912"}, []string{"54483:24191"}},
	} {
		raw, err := doc.InstanceGeometry(ctx, c.owner)
		if err != nil {
			t.Fatal(err)
		}
		resolved, err := doc.ResolveInstanceEdits(ctx, raw)
		if err != nil {
			t.Fatalf("实例 %s: %v", c.owner, err)
		}
		var paths []string
		for _, diagnostic := range resolved.HistoricalPaths {
			paths = append(paths, diagnostic.Record+":"+InstancePathKey(diagnostic.Path))
			if diagnostic.Owner != c.owner || diagnostic.Reason != c.reason || diagnostic.SourceComponent != c.sourceComponent ||
				diagnostic.ActiveComponent == diagnostic.SourceComponent {
				t.Fatalf("实例 %s 诊断来源错误: %+v", c.owner, diagnostic)
			}
		}
		slices.Sort(paths)
		slices.Sort(c.paths)
		if !slices.Equal(paths, c.paths) {
			t.Fatalf("实例 %s 历史路径不符: %v", c.owner, paths)
		}
		seen := make(map[string]bool)
		err = doc.WalkInstance(ctx, c.owner, func(o InstanceOccurrence, children func() error) error {
			_, relative, _ := strings.Cut(o.Path, "/")
			if slices.Contains(c.leaves, relative) {
				seen[relative] = true
				if edited && c.owner == (ID{52977, 33955}) && o.Layer.Transform[2] != 11 {
					t.Fatalf("重开后默认图标叶的位置未保存: %v", o.Layer.Transform)
				}
				if edited && c.owner == (ID{56576, 15669}) && o.Layer.Transform[2] != 13 {
					t.Fatalf("重开后 Examples 活动图标叶的位置未保存: %v", o.Layer.Transform)
				}
			}
			return children()
		})
		if err != nil || len(seen) != len(c.leaves) {
			t.Fatalf("实例 %s 未到达活动叶: %v / %v", c.owner, seen, err)
		}
	}
}

func checkMaterialHistoricalOverrideRejections(t *testing.T, doc *Document, owner, active, leaf ID) {
	t.Helper()
	ctx := t.Context()
	raw, err := doc.InstanceGeometry(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	const missingPath = "57994:10133"
	const archivedName = missingPath + "/57994:9720"
	archivedLeaf := archivedName + "/" + leaf.String()
	current := active.String() + "/" + leaf.String()
	reject := func(t *testing.T, geometry InstanceGeometry) error {
		t.Helper()
		_, err := doc.ResolveInstanceEdits(ctx, geometry)
		if err == nil {
			t.Fatal("严格读取接受了证据不足的覆盖路径")
		}
		return err
	}
	for _, sample := range []struct {
		name, path string
		edit       func(*InstanceEdit)
	}{
		{"未知旧赋值", missingPath, func(e *InstanceEdit) {
			e.ComponentAssignments = []any{map[string]any{"defID": encodeID(ID{756, 5}), "value": map[string]any{}}}
		}},
		{"未证明的旧参数绑定", archivedName, func(e *InstanceEdit) { e.Parameters = map[string]any{"entries": []any{}} }},
		{"旧赋值包含未来字段", missingPath, func(e *InstanceEdit) {
			row := maps.Clone(e.ComponentAssignments[0].(map[string]any))
			row["futureField"] = true
			e.ComponentAssignments = []any{row}
		}},
		{"显式换件不视作属性迁移", active.String(), func(e *InstanceEdit) { e.Replacement = &doc.nodes[leaf].Parent }},
		{"根显式替换即使指回原主件也保持严格", raw.Definition.String(), func(e *InstanceEdit) { e.Replacement = &raw.Definition }},
		{"显式替换依赖缺失", active.String(), func(e *InstanceEdit) { e.Replacement = &ID{7, 0} }},
	} {
		t.Run(sample.name, func(t *testing.T) {
			g := raw
			g.Overrides = maps.Clone(g.Overrides)
			edit := g.Overrides[sample.path]
			sample.edit(&edit)
			g.Overrides[sample.path] = edit
			err := reject(t, g)
			if sample.name == "显式替换依赖缺失" {
				if _, ok := errors.AsType[*MissingComponentError](err); !ok {
					t.Fatalf("缺少替换主组件未报告来源依赖：%v", err)
				}
			}
		})
	}
	t.Run("旧路径上的派生记录仍需完整定位", func(t *testing.T) {
		g := raw
		g.Derived = maps.Clone(g.Derived)
		g.Derived[archivedLeaf] = InstanceEdit{Path: raw.Overrides[archivedLeaf].Path, derivedRecord: true}
		reject(t, g)
	})
	t.Run("旧声明和活动声明可使用不同载荷", func(t *testing.T) {
		g := raw
		g.Overrides = maps.Clone(g.Overrides)
		edit := g.Overrides[current]
		edit.Typography = maps.Clone(edit.Typography)
		edit.Typography["fontSize"] = float32(12)
		g.Overrides[current] = edit
		resolved, err := doc.ResolveInstanceEdits(ctx, g)
		if err != nil || len(resolved.HistoricalPaths) != 3 || resolved.Overrides[current].Typography["fontSize"] != float32(12) {
			t.Fatalf("历史诊断影响了活动的字号声明：%v / %v", resolved.HistoricalPaths, err)
		}
	})
	t.Run("活动覆盖键参与匹配和歧义判定", func(t *testing.T) {
		old := ID{57994, 10133}
		first := doc.nodes[ID{58665, 37347}]
		second := doc.nodes[ID{58665, 37348}]
		a, b := first.OverrideKey, second.OverrideKey
		defer func() { first.OverrideKey, second.OverrideKey = a, b }()
		first.OverrideKey = &old
		reject(t, raw)
		second.OverrideKey = &old
		if err := reject(t, raw); !strings.Contains(err.Error(), "同时匹配") {
			t.Fatalf("歧义覆盖键没有交给普通解析器：%v", err)
		}
	})
	t.Run("缺少放置主组件", func(t *testing.T) {
		master := doc.nodes[raw.Definition]
		delete(doc.nodes, master.ID)
		defer func() { doc.nodes[master.ID] = master }()
		dependency, ok := errors.AsType[*MissingComponentError](reject(t, raw))
		if !ok || dependency.Target != master.ID || len(dependency.Source.Overrides) != 6 {
			t.Fatalf("缺失主组件未保留源证据：%+v", dependency)
		}
	})
	t.Run("同一 Sheets 声明也可通过活动覆盖键命中", func(t *testing.T) {
		const original = "53211:27574/51525:5221/54616:25400"
		const effective = "53211:27574/58665:37236/54616:25400"
		const remaining = "53211:27577/51525:5221/54616:25406"
		g, err := doc.InstanceGeometry(ctx, ID{53198, 27849})
		if err != nil {
			t.Fatal(err)
		}
		alias := ID{51525, 5221}
		active := doc.nodes[ID{58665, 37236}]
		container := doc.nodes[active.Parent]
		before, prior := active.OverrideKey, container.OverrideKey
		defer func() { active.OverrideKey, container.OverrideKey = before, prior }()
		active.OverrideKey = &alias
		resolved, err := doc.ResolveInstanceEdits(ctx, g)
		if err != nil || !slices.Equal(resolved.UnmatchedHistoricalOverrides, []string{remaining}) ||
			!maps.EqualFunc(resolved.Overrides[effective].FillStyle, g.Overrides[original].FillStyle, func(a, b any) bool {
				left, _ := ComponentPropertyID(a)
				right, _ := ComponentPropertyID(b)
				return left == right
			}) {
			t.Fatalf("活动声明被误判为历史覆盖: %v / %v", resolved.HistoricalPaths, err)
		}
		container.OverrideKey = &alias
		ambiguity, ok := errors.AsType[ambiguousInstanceSegment](reject(t, g))
		if !ok || ambiguity.segment != alias {
			t.Fatalf("活动覆盖键的歧义被误判为缺失: %+v", ambiguity)
		}
	})
	t.Run("缺少 Sheets 嵌套主组件", func(t *testing.T) {
		g, err := doc.InstanceGeometry(ctx, ID{53198, 27849})
		if err != nil {
			t.Fatal(err)
		}
		master := doc.nodes[ID{57994, 10134}]
		delete(doc.nodes, master.ID)
		defer func() { doc.nodes[master.ID] = master }()
		dependency, ok := errors.AsType[*MissingComponentError](reject(t, g))
		if !ok || dependency.Target != master.ID || dependency.Instance != (ID{53211, 27574}) {
			t.Fatalf("可达的缺失源被误判为历史覆盖: %+v", dependency)
		}
	})
	t.Run("找不到独立旧实例不能证明来源", func(t *testing.T) {
		id := ID{57994, 9720}
		archived := doc.nodes[id]
		delete(doc.nodes, id)
		defer func() { doc.nodes[id] = archived }()
		missing, ok := errors.AsType[missingInstanceSegment](reject(t, raw))
		if !ok || missing.id != (ID{57994, 10133}) {
			t.Fatalf("未证明的旧来源缺少失配诊断: %+v", missing)
		}
	})
}

func TestUnaddressedPropertyDoesNotMaskUnknownActiveClaim(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "历史覆盖")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	master := occurrenceTestLayer(t, doc, page, "SYMBOL", 40, 20, 0, 0, nil)
	child := occurrenceTestLayer(t, doc, master, "RECTANGLE", 10, 10, 0, 0, nil)
	missing := ID{Session: 7, Local: 24}
	old := map[string]any{"guidPath": occurrenceTestPath(missing), "name": "旧名称"}
	instance := func(overrides []any) ID {
		return occurrenceTestLayer(t, doc, page, "INSTANCE", 40, 20, 0, 0, map[string]any{
			"symbolData": map[string]any{"symbolID": encodeID(master), "symbolOverrides": overrides},
		})
	}
	known := instance([]any{old})
	masked := instance([]any{old, map[string]any{"guidPath": occurrenceTestPath(child), "mask": true}})
	// 把矩形改成页面属于结构字段修改。
	unknown := instance([]any{old, map[string]any{"guidPath": occurrenceTestPath(child), "type": "CANVAS"}})
	doc = reopenOccurrenceTest(t, doc)
	oldPayload := materialInstanceSourceEvidence(t, doc, known)
	path := InstancePathKey([]ID{known, child})
	if _, err := doc.SetInstanceChildGeometry(ctx, path, GeometryChange{X: new(float32(5))}); err != nil {
		t.Fatal(err)
	}
	doc = reopenOccurrenceTest(t, doc)
	occurrence, err := doc.instanceGeometryTarget(ctx, known, path)
	if err != nil || occurrence.Layer.Transform[2] != 5 || materialInstanceSourceEvidence(t, doc, known) != oldPayload {
		t.Fatalf("保存重开未保留子层编辑和原始覆盖字节: %v", err)
	}
	var activeMask bool
	if err := doc.WalkInstance(ctx, masked, func(layer InstanceOccurrence, children func() error) error {
		if layer.Path == InstancePathKey([]ID{masked, child}) {
			activeMask = layer.Layer.IsMask
		}
		return children()
	}); err != nil || !activeMask {
		t.Fatalf("旧名称覆盖导致活动蒙版失效：mask=%t, err=%v", activeMask, err)
	}
	if err := doc.WalkInstance(ctx, unknown, func(_ InstanceOccurrence, children func() error) error {
		return children()
	}); err == nil || !strings.Contains(err.Error(), "路径 "+child.String()+" 的字段 \"type\"") {
		t.Fatalf("失配的旧名称遮蔽了活动路径的未知声明: %v", err)
	}
	raw, err := doc.InstanceGeometry(ctx, known)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := doc.ResolveInstanceEdits(ctx, raw)
	if err != nil || len(resolved.Overrides) != 0 || len(resolved.HistoricalPaths) != 1 ||
		resolved.HistoricalPaths[0].MissingSegment != missing || resolved.HistoricalPaths[0].ActiveComponent != master {
		t.Fatalf("旧声明仍有活动目标或缺少结构化诊断: %v / %v", resolved.HistoricalPaths, err)
	}
	doc.nodes[child].OverrideKey = &missing
	resolved, err = doc.ResolveInstanceEdits(ctx, raw)
	edit := resolved.Overrides[child.String()]
	if err != nil || len(resolved.HistoricalPaths) != 0 || edit.Name == nil || *edit.Name != "旧名称" {
		t.Fatalf("恢复有效覆盖键后没有应用原声明: %+v / %v", edit, err)
	}
}

func materialInstanceSourceEvidence(t *testing.T, doc *Document, owner ID) [32]byte {
	t.Helper()
	digest := sha256.New()
	if err := doc.VisitFields(t.Context(), owner, func(field *kiwi.Field, raw []byte) error {
		if field.Name != "derivedSymbolData" {
			io.WriteString(digest, field.Name)
			digest.Write(raw)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return [32]byte(digest.Sum(nil))
}

func materialDerivedEvidence(t *testing.T, doc *Document, owner ID, editedPath string) [32]byte {
	t.Helper()
	ctx := t.Context()
	digest := sha256.New()
	err := doc.VisitFields(ctx, owner, func(field *kiwi.Field, raw []byte) error {
		if field.Name != "derivedSymbolData" {
			return nil
		}
		return field.VisitRecords(ctx, raw, func(def *kiwi.Definition, row []byte) error {
			pathField := def.Field("guidPath")
			rawPath, err := lookupField(ctx, def, row, pathField.Name)
			if err != nil {
				return err
			}
			path, err := readInstancePath(ctx, pathField, rawPath)
			if err != nil {
				return err
			}
			if InstancePathKey(path) != editedPath {
				digest.Write(row)
				return nil
			}
			return def.Visit(ctx, row, func(f *kiwi.Field, raw []byte) error {
				if f.Name != "transform" {
					io.WriteString(digest, f.Name)
					digest.Write(raw)
				}
				return nil
			})
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	return [32]byte(digest.Sum(nil))
}

func materialRecordDigest(doc *Document, edited ...int) [32]byte {
	digest := sha256.New()
	for i, record := range doc.records {
		if !slices.Contains(edited, i) {
			digest.Write(record)
		}
	}
	return [32]byte(digest.Sum(nil))
}

func assertMaterialArchiveResources(t *testing.T, source, saved *Archive) {
	t.Helper()
	if len(saved.members) != len(source.members) {
		t.Fatal("资源成员数量改变")
	}
	for name, original := range source.members {
		if original == source.canvas {
			continue
		}
		member := saved.members[name]
		if member == nil || member.CRC32 != original.CRC32 || member.Method != original.Method {
			t.Fatalf("资源成员 %s 的归档信息改变", name)
		}
		before, err := original.OpenRaw()
		if err != nil {
			t.Fatal(err)
		}
		after, err := member.OpenRaw()
		if err != nil {
			t.Fatal(err)
		}
		a, b := sha256.New(), sha256.New()
		if _, err := io.Copy(a, before); err != nil {
			t.Fatal(err)
		}
		if _, err := io.Copy(b, after); err != nil || !bytes.Equal(a.Sum(nil), b.Sum(nil)) {
			t.Fatalf("资源成员 %s 的原始数据改变：%v", name, err)
		}
	}
}

func TestReplacedMaterialToolbarKeepsPriorPropertySelectionScoped(t *testing.T) {
	ctx := t.Context()
	doc, err := OpenDocument(ctx, openFixture(t, "material3"))
	if err != nil {
		t.Fatal(err)
	}
	owner, replacement := ID{58467, 9074}, ID{58027, 76106}
	raw, err := doc.InstanceGeometry(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	key := "58694:34254/58031:80725"
	edit, ok := raw.Overrides[key]
	if !ok {
		t.Fatal("原稿缺少待查历史属性")
	}
	resolved, err := doc.ResolveReplacedInstanceEdits(ctx, raw, replacement)
	if err != nil {
		t.Fatal(err)
	}
	if _, active := resolved.Overrides[key]; active || !slices.ContainsFunc(resolved.HistoricalPaths, func(p InstancePathDiagnostic) bool {
		return p.Owner == owner && p.Reason == "replaced-component" && p.Record == "property" &&
			p.SourceComponent == raw.Definition && p.ActiveComponent == replacement && p.SourceTarget == (ID{58031, 80725}) && slices.Equal(p.Path, edit.Path)
	}) {
		t.Fatalf("未在原放置上定位归档属性：%+v", resolved.HistoricalPaths)
	}
	edit = raw.Derived[key]
	edit.Path = slices.Clone(edit.Path)
	edit.Path[len(edit.Path)-1] = ID{999999, 999999}
	raw.Derived = maps.Clone(raw.Derived)
	raw.Derived[InstancePathKey(edit.Path)] = edit
	if _, err := doc.ResolveReplacedInstanceEdits(ctx, raw, replacement); err == nil {
		t.Fatal("新旧放置中都无法定位的派生几何被误归档")
	}
}
