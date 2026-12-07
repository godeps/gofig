package canvas

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"strings"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	figprepare "github.com/godeps/gofig/prepare"
)

func TestLargePageSourceNavigationPreservesReadOnlyStateAndPendingReviews(t *testing.T) {
	ctx := t.Context()
	doc, err := figcodec.NewDocument(ctx, "Editable source")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	id, err := doc.AddLayer(ctx, figcodec.LayerSpec{Parent: page, Name: "layer", Kind: "RECTANGLE", Bounds: figcodec.Bounds{Width: 20, Height: 10}})
	if err != nil {
		t.Fatal(err)
	}
	block := fmt.Errorf("%w: original source unavailable", figprepare.ErrUnsupported)
	s := nativeSession{ctx: ctx, doc: doc, page: page, paged: true, pageBlock: block, spec: Spec{MaxSteps: 8}}
	call := func(name, args string) Reply {
		t.Helper()
		reply, err := s.Do(Command{Action: "tool", Name: name, Args: jsontext.Value(args)})
		if err != nil {
			t.Fatal(err)
		}
		return reply
	}
	if got := call("list_pages", `{"offset":1}`); got.Error != "" || !strings.Contains(got.Text, `"pages":[]`) {
		t.Fatal(got)
	}
	args := fmt.Sprintf(`{"id":%q}`, id.String())
	if got := call("get_node", args); got.Error != "" || !strings.Contains(got.Text, "layer") {
		t.Fatal(got)
	}
	edit := fmt.Sprintf(`{"id":%q,"opacity":0.5}`, id.String())
	if got := call("update_node", edit); got.Error != block.Error() {
		t.Fatal(got)
	}
	if got := call("select_page", `{"id":"0:0"}`); got.Error == "" || s.page != page || s.pageBlock != block {
		t.Fatal(got)
	}
	if got := call("select_page", fmt.Sprintf(`{"id":%q}`, page.String())); got.Error != "" || s.pageBlock != nil {
		t.Fatal(got)
	}
	if got := call("update_node", edit); got.Error != "" || !s.pendingReviews[page] {
		t.Fatal(got)
	}
	var listing struct {
		Pages []struct {
			NeedsPreview bool `json:"needsPreview"`
		} `json:"pages"`
	}
	if got := call("list_pages", `{}`); got.Error != "" || json.Unmarshal([]byte(got.Text), &listing) != nil || len(listing.Pages) != 1 || !listing.Pages[0].NeedsPreview {
		t.Fatal(got)
	}
	s.previewed = s.revision // A preview of another page cannot release this edit.
	if _, err := s.finalize(); err == nil || !strings.Contains(err.Error(), "each edited page") {
		t.Fatal(err)
	}
	s.spec.SelectionIDs = []string{id.String()}
	if got := call("select_page", fmt.Sprintf(`{"id":%q}`, page.String())); got.Error == "" {
		t.Fatal("explicit selection escaped")
	}
}

func TestNativeReadKnownLayerOnAnotherPublicPage(t *testing.T) {
	s := &nativeSession{ctx: t.Context(), spec: Spec{
		InputPath: "../testdata/fixtures/variable-override-precedence.fig",
		OutputDir: t.TempDir(), MaxSteps: 10,
	}}
	t.Cleanup(s.Close)
	if err := s.openDocument(); err != nil {
		t.Fatal(err)
	}
	if err := s.selectPage(); err != nil {
		t.Fatal(err)
	}
	page := s.page
	call := func(tool, id string) Reply {
		t.Helper()
		args := fmt.Sprintf(`{"id":%q}`, id)
		if tool == "get_node" {
			args = fmt.Sprintf(`{"id":%q,"depth":0}`, id)
		}
		reply, err := s.Do(Command{Action: "tool", Name: tool, Args: jsontext.Value(args)})
		if err != nil {
			t.Fatal(err)
		}
		return reply
	}
	for _, tool := range []string{"get_node", "get_jsx"} {
		other := call(tool, "9:1468")
		if other.Error != "" || !strings.Contains(other.Text, `"name":"_alert"`) || s.page != page {
			t.Fatalf("%s 跨页只读结果不符: %+v", tool, other)
		}
		if container := call(tool, "0:2"); container.Error != "" || !strings.Contains(container.Text, "Internal Only Canvas") {
			t.Fatalf("缺少依赖图层的父页面 %s: %v", tool, container)
		}
		for _, id := range []string{"8:1215", "999999:1"} {
			if reply := call(tool, id); reply.Error == "" {
				t.Fatalf("%s 读取了系统页、内部图层或缺失项 %s", tool, id)
			}
		}
		s.paged = true
		if reply := call(tool, "9:1468"); reply.Error == "" {
			t.Fatalf("%s 越过大稿的分页边界", tool)
		}
		s.paged = false
		s.spec.SelectionIDs = []string{"8:1437"}
		if reply := call(tool, "9:1468"); reply.Error == "" {
			t.Fatalf("%s 越过选区所在的工作页", tool)
		}
		s.spec.SelectionIDs = nil
	}
}
