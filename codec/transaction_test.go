package codec

import (
	"errors"
	"slices"
	"testing"
)

func TestDocumentTransactionCopiesOnlyWrittenNodesAndRollsBackNestedChanges(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "original")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	first, err := doc.AddLayer(ctx, LayerSpec{Parent: page, Kind: "RECTANGLE", Name: "first", Bounds: Bounds{Width: 10, Height: 10}})
	if err != nil {
		t.Fatal(err)
	}
	second, err := doc.AddLayer(ctx, LayerSpec{Parent: page, Kind: "RECTANGLE", Name: "second", Bounds: Bounds{Width: 20, Height: 20}})
	if err != nil {
		t.Fatal(err)
	}
	originalPage, originalFirst, originalSecond := doc.nodes[page], doc.nodes[first], doc.nodes[second]
	rollback := errors.New("rollback")
	err = doc.Edit(func(draft *Document) error {
		if draft.nodes[first] != originalFirst || draft.nodes[second] != originalSecond {
			t.Fatal("事务打开时复制了未动的节点")
		}
		if err := draft.Rename(ctx, first, "outer"); err != nil {
			return err
		}
		if draft.nodes[first] == originalFirst || draft.nodes[second] != originalSecond {
			t.Fatal("首次写入未隔离")
		}
		err := draft.Edit(func(inner *Document) error {
			if err := inner.Rename(ctx, first, "inner"); err != nil {
				return err
			}
			if err := inner.Delete(ctx, second); err != nil {
				return err
			}
			return rollback
		})
		n, _ := draft.Node(first)
		if !errors.Is(err, rollback) || n.Name != "outer" || draft.nodes[second] == nil || len(draft.nodes[page].Children) != 2 {
			t.Fatal("内层回滚改变了外层")
		}
		if err := draft.Delete(ctx, second); err != nil {
			return err
		}
		return rollback
	})
	if !errors.Is(err, rollback) || doc.nodes[first] != originalFirst || doc.nodes[second] != originalSecond ||
		doc.nodes[page] != originalPage || originalFirst.Name != "first" || !slices.Equal(originalPage.Children, []ID{first, second}) {
		t.Fatal("外层失败改变原图层或同级顺序")
	}
	err = doc.Edit(func(draft *Document) error { return draft.Rename(ctx, first, "committed") })
	if err != nil || doc.nodes[first] == originalFirst || originalFirst.Name != "first" || doc.nodes[second] != originalSecond {
		t.Fatalf("成功提交或未编辑节点有误: %v", err)
	}
}
