package canvas

import (
	"github.com/godeps/gofig/internal/testfixture"

	"encoding/json/jsontext"
	"fmt"
	"io"
	"path/filepath"
	"reflect"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	figpreview "github.com/godeps/gofig/preview"
	figrender "github.com/godeps/gofig/render"
)

func TestNativePlacedTypographyEditRoundTrip(t *testing.T) {
	testNativePlacedTypographyEditRoundTrip(t, Native{Font: "DejaVu Sans"})
}

func testNativePlacedTypographyEditRoundTrip(t *testing.T, backend Native) {
	for _, sample := range []struct {
		file, id, source string
		draws            int
	}{
		{"gold-preview.fig", "1:3491", "1:1074", 31},
		{"gold-preview.fig", "1:3501", "1:1111", 79},
		{"gold-preview.fig", "1:3517", "1:3366", 36},
		{"material3.fig", "55595:3790", "52040:21483", 60},
	} {
		t.Run(sample.id, func(t *testing.T) {
			ctx := t.Context()
			input := testfixture.Require(t, filepath.Join("..", "testdata", "fixtures", sample.file))
			dir := t.TempDir()
			open := func(path string) *nativeSession {
				t.Helper()
				spec := Spec{InputPath: path, OutputDir: dir, SelectionIDs: []string{sample.id}, MaxSteps: 4}
				if backend.Renderer != nil {
					session, _, err := backend.Open(ctx, spec)
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(session.Close)
					return session.(*nativeSession)
				}
				session := &nativeSession{ctx: ctx, spec: spec, backend: backend}
				t.Cleanup(session.Close)
				if _, err := session.start(); err != nil {
					t.Fatal(err)
				}
				return session
			}
			id, err := figcodec.ParseID(sample.id)
			if err != nil {
				t.Fatal(err)
			}
			call := func(s *nativeSession, name, arguments string) Reply {
				t.Helper()
				reply, err := s.Do(Command{Action: "tool", Name: name, Args: jsontext.Value(arguments)})
				if err != nil || reply.Error != "" {
					t.Fatalf("工具 %s: %v / %s", name, err, reply.Error)
				}
				return reply
			}
			capture := func(s *nativeSession) figrender.Frame {
				t.Helper()
				bounds, found, err := s.exportBounds([]figcodec.ID{id})
				if err != nil || !found || bounds.Width <= 0 || bounds.Height <= 0 {
					t.Fatalf("原生导出范围无效: %v", err)
				}
				view := figpreview.Viewport{Bounds: bounds, Width: max(1, int(bounds.Width)), Height: max(1, int(bounds.Height))}
				frame, err := s.currentLayout().SelectionFrame(ctx, []figcodec.ID{id}, view)
				if err != nil {
					t.Fatal(err)
				}
				return frame
			}
			export := func(s *nativeSession) string {
				t.Helper()
				if backend.Renderer == nil {
					return ""
				}
				reply := call(s, "export_image", fmt.Sprintf(`{"ids":[%q],"format":"PNG"}`, sample.id))
				if reply.Image == nil || reply.Image.MIME != "image/png" || reply.Image.Base64 == "" {
					t.Fatal("原生工具未导出 PNG")
				}
				return reply.Image.Base64
			}
			session := open(input)
			original := capture(session)
			originalPNG := export(session)
			if len(original.Draws) != sample.draws {
				t.Fatalf("原始范围收到 %d 条绘制，期望 %d", len(original.Draws), sample.draws)
			}
			source := componentRecordFields(t, session.doc, sample.source)
			placed := componentRecordFields(t, session.doc, sample.id)
			call(session, "update_node", fmt.Sprintf(`{"id":%q,"opacity":0.5}`, sample.id))
			edited := capture(session)
			if len(edited.Draws) != len(original.Draws)+2 || edited.Draws[0].Op != figrender.BeginOpacityGroup ||
				edited.Draws[0].ARGB>>24 != 128 || edited.Draws[len(edited.Draws)-1].Op != figrender.EndGroup ||
				!reflect.DeepEqual(original.Draws, edited.Draws[1:len(edited.Draws)-1]) {
				t.Fatal("放置编辑未保留所有原始路径和字形位置")
			}
			editedPNG := export(session)
			if backend.Renderer != nil && editedPNG == originalPNG {
				t.Fatal("实际 Skia PNG 未体现原生会话的透明度编辑")
			}
			saved, err := session.writeArtifact("typography-roundtrip.fig", maxFIG, func(output io.Writer) error {
				return session.doc.Write(ctx, output)
			})
			if err != nil {
				t.Fatal(err)
			}
			reopened := open(filepath.Join(dir, saved.Path))
			if !reflect.DeepEqual(capture(reopened), edited) || export(reopened) != editedPNG {
				t.Fatal("新会话重开后绘制结果改变")
			}
			restored := componentRecordFields(t, reopened.doc, sample.id)
			if restored["opacity"] == placed["opacity"] {
				t.Fatal("实例透明度未写回 FIG")
			}
			delete(restored, "opacity")
			delete(placed, "opacity")
			if !reflect.DeepEqual(placed, restored) || !reflect.DeepEqual(source, componentRecordFields(t, reopened.doc, sample.source)) {
				t.Fatal("重新保存改写了源字形、文字或放置缓存")
			}
			t.Logf("%s 原始范围 %d×%d，编辑及重开匹配 %d 条绘制", sample.id, original.Width, original.Height, len(edited.Draws))
		})
	}
}
