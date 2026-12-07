package codec

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"image"
	"image/png"
	"testing"
)

func TestSetCreatedInlineTextRejectsSplitSurrogate(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	doc, err := NewDocument(ctx, "Inline")
	if err != nil {
		t.Fatal(err)
	}
	id, err := doc.AddLayer(ctx, LayerSpec{
		Parent: doc.Pages()[0], Kind: "TEXT", Text: "😀!",
		FontFamily: "Inter", FontStyle: "Regular", FontSize: 14,
	})
	if err != nil {
		t.Fatal(err)
	}
	run := InlineTextRun{Start: 1, End: 2, Style: InlineTextStyle{Size: new(float32(24))}}
	if _, err := doc.SetCreatedInlineText(ctx, id, []InlineTextRun{run}, nil); err == nil {
		t.Fatal("接受了切分代理对的字符覆盖")
	}
	source, _, err := doc.TextData(ctx, id)
	if err != nil || len(source) != 1 || source["characters"] != "😀!" {
		t.Fatalf("失败写入污染原始文字: %v, %v", source, err)
	}
	run.Start = 0
	live, err := doc.SetCreatedInlineText(ctx, id, []InlineTextRun{run}, nil)
	if err != nil || !live {
		t.Fatalf("完整代理对未能写入有效覆盖: %v, %v", live, err)
	}
}

func TestCreatedInlineImageIsStoredAtomicallyAndReopens(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "Inline image")
	if err != nil {
		t.Fatal(err)
	}
	layer, err := doc.AddLayer(ctx, LayerSpec{Parent: doc.Pages()[0], Kind: "TEXT", Text: "AB", FontFamily: "Inter", FontStyle: "Regular", FontSize: 14})
	if err != nil {
		t.Fatal(err)
	}
	var source bytes.Buffer
	if err := png.Encode(&source, image.NewNRGBA(image.Rect(0, 0, 3, 2))); err != nil {
		t.Fatal(err)
	}
	hash := sha1.Sum(source.Bytes())
	paint := LayerPaint{Paint: Paint{Kind: "IMAGE", Opacity: 1, Visible: true, ImageMode: "FILL"}, ImageData: source.Bytes()}
	run := InlineTextRun{Start: 0, End: 1, Style: InlineTextStyle{Fills: []LayerPaint{paint}}}
	if _, err := doc.SetCreatedInlineText(ctx, layer, []InlineTextRun{run, run}, nil); err == nil || len(doc.ImageIDs()) != 0 {
		t.Fatalf("无效的重叠区间留下了图像: %v, %v", err, doc.ImageIDs())
	}
	if _, err := doc.SetCreatedInlineText(ctx, layer, []InlineTextRun{run}, nil); err != nil {
		t.Fatal(err)
	}
	reopened := reopenSizingDocument(t, doc)
	src, _, err := reopened.TextData(ctx, layer)
	if err != nil {
		t.Fatal(err)
	}
	table := TextStyleTable(src)
	entry, ok := table[1]["fillPaints"].([]any)
	if !ok || len(entry) != 1 {
		t.Fatalf("缺少原生文字图片填充：%v", table)
	}
	record := entry[0].(map[string]any)
	if record["type"] != "IMAGE" || !bytes.Equal(record["image"].(map[string]any)["hash"].([]byte), hash[:]) {
		t.Fatalf("重开后字符区间图像引用已变: %v", record)
	}
	got, err := reopened.Image(ctx, hex.EncodeToString(hash[:]))
	if err != nil || !bytes.Equal(got, source.Bytes()) {
		t.Fatalf("字符区间独用的图像未随稿保存: %v", err)
	}
}

func TestAuthoredListSelectionForLiveLayout(t *testing.T) {
	for _, tc := range []struct {
		name     string
		truncate bool
		maxLines int32
		hanging  bool
		level    int32
	}{
		{name: "ordinary", level: 1},
		{name: "truncate", truncate: true, level: 1},
		{name: "single-line", truncate: true, maxLines: 1, level: 1},
		{name: "hanging", hanging: true, level: 1},
		{name: "unsupported-nesting", truncate: true, maxLines: 1, level: 6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			doc, err := NewDocument(ctx, "List")
			if err != nil {
				t.Fatal(err)
			}
			id, err := doc.AddLayer(ctx, LayerSpec{
				Parent: doc.Pages()[0], Kind: "TEXT", Text: "Item", FontFamily: "Inter", FontStyle: "Regular", FontSize: 14,
				Typography: LayerTypography{HangingList: tc.hanging},
			})
			if err != nil {
				t.Fatal(err)
			}
			if tc.truncate {
				node, _ := doc.Node(id)
				format := node.TextFormat
				format.Truncate, format.MaxLines = true, tc.maxLines
				if err := doc.SetTextFormat(ctx, id, format); err != nil {
					t.Fatal(err)
				}
			}
			paragraphs := []InlineTextParagraph{{List: "ordered", Level: tc.level}}
			created, createErr := doc.SetCreatedInlineText(ctx, id, nil, paragraphs)
			replaced, replaceErr := doc.ReplaceInlineText(ctx, id, "Updated", nil, paragraphs)
			if tc.level > 5 {
				if created || replaced || createErr == nil || replaceErr == nil {
					t.Fatalf("超深列表应拒绝新建和替换: (%v, %v), (%v, %v)", created, createErr, replaced, replaceErr)
				}
				if node, _ := doc.Node(id); node.Text != "Item" {
					t.Fatalf("拒绝替换后原文变成了 %q", node.Text)
				}
				return
			}
			if !created || createErr != nil || !replaced || replaceErr != nil {
				t.Fatalf("列表应支持实时排版: 新建 (%v, %v)，替换 (%v, %v)", created, createErr, replaced, replaceErr)
			}
		})
	}
}
