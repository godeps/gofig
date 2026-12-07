package codec

import (
	"bytes"
	"testing"
)

// 已经由编辑器保存过的原件同样可以作为下一轮并行修改的共同基线。
func TestMergeArchivesEditorSavedBaselineWithDirectory(t *testing.T) {
	rename := func(base *Archive, id ID, name string) *Archive {
		t.Helper()
		doc := mergeDoc(t, base)
		if err := doc.Rename(t.Context(), id, name); err != nil {
			t.Fatal(err)
		}
		var saved bytes.Buffer
		if err := doc.Write(t.Context(), &saved); err != nil {
			t.Fatal(err)
		}
		return openMergeBytes(t, saved.Bytes())
	}
	base := rename(openFixture(t, "circle-text"), ID{0, 3}, "Shared working copy")
	layout, err := inspectMergeZIP(t.Context(), base)
	if err != nil || layout == nil {
		t.Fatalf("编辑过的完整 ZIP 无法重开: %v", err)
	}
	first, second := ID{0, 5}, ID{0, 6}
	current, candidate := rename(base, first, "New headline"), rename(base, second, "New price")
	result := mergeResult(t, base, current, candidate, nil)
	got := mergeDoc(t, result)
	if got.nodes[first].Name != "New headline" || got.nodes[second].Name != "New price" {
		t.Fatal("从已保存基线继续合并时丢失独立修改")
	}
	assertMergeMemberBytes(t, base, result, "images/", "thumbnail.png", "meta.json")
	// 带描述符标志且缺少描述符的普通空文件不能按已知目录布局处理。
	raw := []byte(archiveMergeBytes(t, base))
	for _, entry := range layout.entries {
		if entry.member.Name != "images/" {
			continue
		}
		copy(raw[entry.local+30:], "imagesX")
		copy(raw[layout.directory+int64(entry.header)+46:], "imagesX")
		invalid := openMergeBytes(t, raw)
		unsupported, err := inspectMergeZIP(t.Context(), invalid)
		if err != nil || unsupported != nil {
			t.Fatalf("普通成员缺少描述符的检查失效: %v", err)
		}
		return
	}
	t.Fatal("测试原件缺少保存后的空目录")
}
