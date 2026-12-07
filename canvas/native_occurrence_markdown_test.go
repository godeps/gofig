package canvas

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"reflect"
	"strings"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestNativeOccurrenceMarkdownRollsBackWhenDrawingFails(t *testing.T) {
	t.Parallel()
	s := inlineTestSession(t)
	s.spec.MaxSteps = 2
	master := mutationLayer(t, s, s.page, "FRAME", "主组件", figcodec.Bounds{Width: 120, Height: 48})
	label := mutationLayer(t, s, master, "TEXT", "主文字", figcodec.Bounds{Width: 110, Height: 24})
	if err := s.doc.DeclareDesignContainer(s.ctx, master, "SYMBOL", nil, true); err != nil {
		t.Fatal(err)
	}
	owner := mutationLayer(t, s, s.page, "FRAME", "放置", figcodec.Bounds{Width: 120, Height: 48})
	if err := s.doc.DeclareDesignContainer(s.ctx, owner, "INSTANCE", &master, false); err != nil {
		t.Fatal(err)
	}
	s.selection, s.spec.SelectionIDs = []figcodec.ID{owner}, []string{owner.String()}
	path := owner.String() + "/" + label.String()
	before := componentRecordFields(t, s.doc, owner.String())
	args, err := json.Marshal(map[string]any{"id": path, "markdown": true, "text": "# New\n\n- **item**"})
	if err != nil {
		t.Fatal(err)
	}
	reply, err := s.Do(Command{Action: "tool", Name: "set_text", Args: jsontext.Value(args)})
	if err != nil || !strings.Contains(reply.Error, "Skia") || s.revision != 0 ||
		!reflect.DeepEqual(before, componentRecordFields(t, s.doc, owner.String())) {
		t.Fatalf("绘制失败后留下了实例覆盖或版本: %+v / %v", reply, err)
	}
}
