package canvas

import (
	"encoding/json/v2"
	"slices"
	"strings"
	"testing"
)

func TestStaticLayerRefWarnsAfterEachLayer(t *testing.T) {
	s := newDesignTestSession(t, Native{})
	jsx := `<Frame ref="root" name="Parent"><Frame ref={null} name="Nested"><Rectangle ref={{id:"not a handle"}} name="Child"/></Frame><Text ref="label">Hi</Text></Frame>`
	render := func(source string) ([]string, error) {
		t.Helper()
		data, err := json.Marshal(map[string]string{"jsx": source})
		if err != nil {
			t.Fatal(err)
		}
		reply, err := s.render(data)
		if err != nil {
			return nil, err
		}
		var saved struct {
			Warnings []string `json:"warnings"`
		}
		if err = json.Unmarshal([]byte(reply.Text), &saved); err != nil {
			t.Fatal(err)
		}
		return saved.Warnings, nil
	}
	got, err := render(jsx)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{`ref on "Child" is not a ref() and is ignored.`, `ref on "Nested" is not a ref() and is ignored.`, `ref on "Text" is not a ref() and is ignored.`, `ref on "Parent" is not a ref() and is ignored.`}
	if !slices.Equal(got, want) {
		t.Fatalf("warnings %q, want %q", got, want)
	}
	for _, source := range []string{`<Text><Span ref={null}>Hi</Span></Text>`, `<Text><Paragraph ref="paragraph">Hi</Paragraph></Text>`, `<Sticky ref="note">Hi</Sticky>`, `<Shape ref="shape">Hi</Shape>`, `<Connector ref="wire" from={{x:0,y:0}} to={{x:2,y:3}}/>`, `<Frame ref={ref()}/>`} {
		if _, err := render(source); err == nil {
			t.Errorf("unexpectedly accepted %s", source)
		}
	}
	got, err = render(`<Rectangle name="Next"/>`)
	if err != nil || len(got) != 0 {
		t.Fatalf("next operation: %v %v", got, err)
	}
	doc := reopenDesignTest(t, s.doc)
	parent, ok := doc.Node(doc.Pages()[0])
	if !ok || len(parent.Children) != 2 {
		t.Fatal("unexpected layers after rejected input")
	}
	r, err := s.getJSX([]byte(`{"id":"` + parent.Children[0].String() + `"}`))
	if err != nil || strings.Contains(r.Text, " ref=") {
		t.Fatalf("get_jsx: %v %s", err, r.Text)
	}
}
