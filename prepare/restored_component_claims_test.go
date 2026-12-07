package prepare

import (
	"slices"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestNuxtFooterRestoresNavigationMenuSourceChildren(t *testing.T) {
	doc := openSceneFixture(t, "nuxtui.fig")
	footers := []figcodec.ID{{Session: 3620, Local: 30649}, {Session: 3756, Local: 211254}}
	scene := projectFixtureOccurrences(t, doc, footers...)
	for _, footer := range footers {
		t.Run(footer.String(), func(t *testing.T) { checkRestoredMenu(t, scene, footer) })
	}
}

func checkRestoredMenu(t *testing.T, scene *sceneProjection, footer figcodec.ID) {
	t.Helper()
	menuDef := figcodec.ID{Session: 1714, Local: 64874}
	childIDs := func(id figcodec.ID) []figcodec.ID {
		t.Helper()
		children, err := preparedChildIDs(scene.nodes[id])
		if err != nil {
			t.Fatal(err)
		}
		return children
	}
	var menu figcodec.ID
	for _, frame := range childIDs(footer) {
		for _, child := range childIDs(frame) {
			if scene.nodes[child]["componentId"] == menuDef.String() {
				menu = child
			}
		}
	}
	if menu == (figcodec.ID{}) {
		t.Fatal("missing Footer's NavigationMenu")
	}
	claims := map[string]string{}
	override := scene.nodes[menu]["instanceOverrides"].(map[string]any)
	entries := override["descendants"].(map[string]any)["entries"].([]preparedEntry)
	targets := map[string]bool{}
	var got, want []string
	for _, entry := range entries {
		key := entry[0].(string)
		got = append(got, key)
		targets[key] = true
		for _, field := range entry[1].(map[string]any)["entries"].([]preparedEntry) {
			if field[0] == "sourceComponentId" {
				claims[entry[0].(string)] = field[1].(string)
			}
		}
	}
	var walk func(figcodec.ID)
	walk = func(parent figcodec.ID) {
		for _, child := range childIDs(parent) {
			if targets[child.String()] {
				want = append(want, child.String())
			}
			walk(child)
		}
	}
	walk(menu)
	if len(want) != 42 || !slices.Equal(got, want) {
		t.Fatalf("Footer descendant map order = %v, want %v", got, want)
	}
	items, defaults := childIDs(menu), childIDs(menuDef)
	if len(items) < 3 || len(items) != len(defaults) {
		t.Fatalf("unexpected item counts %v/%v", items, defaults)
	}
	for i, item := range items[:3] {
		source := defaults[i]
		if claims[item.String()] != source.String() {
			t.Fatalf("item %d lost its source placement", i)
		}
		if i < 2 {
			if scene.nodes[item]["componentId"] == scene.nodes[source]["componentId"] {
				t.Fatalf("item %d should still use a different component", i)
			}
			if claims[childIDs(item)[0].String()] != "" {
				t.Fatalf("menu claimed the child of a different component at item %d", i)
			}
			continue
		}
		if scene.nodes[item]["componentId"] != "1714:62748" || source.String() != "1714:64877" {
			t.Fatalf("unexpected restored item %v / %v", item, source)
		}
		hits := 0
		var compare func(figcodec.ID, figcodec.ID)
		compare = func(target, original figcodec.ID) {
			actual, want := childIDs(target), childIDs(original)
			if len(actual) != len(want) {
				t.Fatalf("%s has %d children, original %s has %d", target, len(actual), original, len(want))
			}
			for j, child := range actual {
				hits++
				if got := claims[child.String()]; got != want[j].String() {
					t.Fatalf("%s %s has source %q, want placed layer %s", child, scene.nodes[child]["name"], got, want[j])
				}
				if scene.nodes[child]["componentId"] == scene.nodes[want[j]]["componentId"] {
					compare(child, want[j])
				}
			}
		}
		compare(item, source)
		if hits != 12 {
			t.Fatalf("expected all 12 restored descendants, found %d", hits)
		}
	}
}

func TestRestoredClaimsValidateStagedIdentityAndStopAtFurtherSwap(t *testing.T) {
	id := func(n uint32) figcodec.ID { return figcodec.ID{Local: n} }
	stage := map[figcodec.ID]stagedLayer{
		id(1): {placement: layerPlacement{children: []figcodec.ID{id(3)}}},
		id(2): {placement: layerPlacement{children: []figcodec.ID{id(4)}}},
		id(3): {source: id(9), placement: layerPlacement{instance: true, hasComponent: true, component: id(7), children: []figcodec.ID{id(5)}}},
		id(4): {source: id(9), placement: layerPlacement{instance: true, hasComponent: true, component: id(8)}},
	}
	e := &componentExpansion{scene: &sceneProjection{projectionLayers: projectionLayers{staged: stage}}}
	var claims []preparedEntry
	if err := e.restoredChildClaims(id(1), id(2), &claims); err != nil {
		t.Fatal(err)
	}
	if len(claims) != 1 || claims[0][0] != "0:3" {
		t.Fatalf("restored correspondence crossed a different component: %v", claims)
	}
	existing := []preparedEntry{{"0:3", preparedOverrideFields([]preparedEntry{{"visible", false}, {"componentId", "0:11"}})}}
	merged, err := e.scene.mergeRestoredClaims(id(1), existing, claims)
	if err != nil {
		t.Fatal(err)
	}
	fields := merged[0][1].(map[string]any)["entries"].([]preparedEntry)
	if len(merged) != 1 || len(fields) != 3 || fields[0] != (preparedEntry{"componentId", "0:11"}) ||
		fields[1] != (preparedEntry{"sourceComponentId", "0:4"}) || fields[2] != (preparedEntry{"visible", false}) {
		t.Fatalf("authored claims changed: %v", merged)
	}
	mismatch := stage[id(4)]
	mismatch.source = id(10)
	stage[id(4)] = mismatch
	claims = nil
	if err := e.restoredChildClaims(id(1), id(2), &claims); err == nil || len(claims) != 0 {
		t.Fatalf("unrelated layer in the same position was accepted: %v, %v", err, claims)
	}
}

func TestRestoredClaimsUseStagedSiblingOrder(t *testing.T) {
	id := func(n uint32) figcodec.ID { return figcodec.ID{Local: n} }
	layers := &projectionLayers{staged: map[figcodec.ID]stagedLayer{
		id(1):  {placement: layerPlacement{children: []figcodec.ID{id(51), id(3)}}},
		id(51): {placement: layerPlacement{children: []figcodec.ID{id(6)}}},
	}}
	claim := func(n uint32) preparedEntry {
		return preparedEntry{id(n).String(), preparedOverrideFields([]preparedEntry{{"visible", false}})}
	}
	original := []preparedEntry{claim(51), claim(3)}
	got, err := layers.mergeRestoredClaims(id(1), original, []preparedEntry{claim(6)})
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, entry := range got {
		keys = append(keys, entry[0].(string))
	}
	if !slices.Equal(keys, []string{"0:51", "0:6", "0:3"}) {
		t.Fatalf("staged descendants out of order: %v", keys)
	}
	if _, err = layers.mergeRestoredClaims(id(1), original, []preparedEntry{claim(9)}); err == nil {
		t.Fatal("accepted override outside its owning instance")
	}
}
