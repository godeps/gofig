package prepare

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/godeps/gofig/bundle"
	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
)

func TestNativeAdmissionChargesCompletedLayerAndPreservesTemplate(t *testing.T) {
	stage := testProjectionStage(t)
	stage.defaults = map[string]map[string]any{
		"TEXT": {"name": "默认", "opacity": float32(1), "visible": true, "textStyleId": "1:1", "fillStyleId": "2:1"},
		"":     {"fromEmptyKind": true},
	}
	runs := []map[string]any{
		{"start": 0, "length": 2, "style": map[string]any{"textStyleId": "1:1"}},
		{"start": 2, "length": 1, "style": map[string]any{"textStyleId": "3:1", "fillStyleId": "2:1"}},
	}
	layers := []map[string]any{
		{},
		{"type": "UNKNOWN", "nullable": nil},
		{"type": "TEXT", "name": "左\n右", "visible": false, "opacity": float32(math.Copysign(0, -1)), "标点\"": "，🙂"},
		{"type": "TEXT", "styleRuns": runs, "source": sourceRecord{FIG: sourceFIG{Layout: map[string]any{}}}},
		{"type": "TEXT", "textStyleId": "7:2", "fillStyleId": nil, "styleRuns": runs, "source": sourceRecord{FIG: sourceFIG{Layout: map[string]any{"scale": float32(0.125), "constraint": "CENTER"}}}},
	}
	records := make([]stagedJSON, len(layers))
	expected := make([][]byte, len(layers))
	for i, layer := range layers {
		full := make(map[string]any)
		completeNode(full, layer, stage.defaults)
		var err error
		expected[i], err = json.Marshal(full, preparedJSONOptions)
		if err != nil {
			t.Fatal(err)
		}
		for _, reusable := range []bool{false, true} {
			logical, offset := stage.logicalBytes, stage.offset
			var template occurrenceTemplate
			if reusable {
				template.Layer = layer
			}
			record, err := stage.validateLayer(layer, template)
			if err != nil || stage.logicalBytes-logical != int64(len(expected[i])) {
				t.Fatalf("layer %d reusable %t: charged %d, want %d: %v", i, reusable, stage.logicalBytes-logical, len(expected[i]), err)
			}
			if reusable {
				records[i] = record
			} else if stage.offset != offset {
				t.Fatalf("terminal layer %d wrote %d unused bytes", i, stage.offset-offset)
			}
		}
	}
	for i, record := range records {
		got, err := stage.readTemplate(record.stageRecord)
		if err != nil || !reflect.DeepEqual(got.Layer, layers[i]) {
			t.Fatalf("template %d changed after other records were staged: %v", i, err)
		}
		gotJSON, err := json.Marshal(record, preparedJSONOptions)
		if err != nil || !bytes.Equal(gotJSON, expected[i]) {
			t.Fatalf("completed template %d changed: %v", i, err)
		}
	}
}

func TestNativeAdmissionEnforcesOriginalStageBudgets(t *testing.T) {
	stage := testProjectionStage(t)
	node := map[string]any{"type": "RECTANGLE", "value": "图层"}
	payload, err := json.Marshal(node, preparedJSONOptions)
	if err != nil {
		t.Fatal(err)
	}
	for _, template := range []occurrenceTemplate{{}, {Layer: node}} {
		stage.logicalBytes = maxStageBytes - int64(len(payload)) + 1
		if _, err := stage.validateLayer(node, template); !errors.Is(err, kiwi.ErrLimit) {
			t.Fatalf("accepted completed record over total budget: %v", err)
		}
		stage.logicalBytes--
		if _, err := stage.validateLayer(node, template); err != nil || stage.logicalBytes != maxStageBytes {
			t.Fatalf("record at exact total budget: %d / %v", stage.logicalBytes, err)
		}
	}
	stage.logicalBytes = 0
	node = map[string]any{"s": ""}
	shell, err := json.Marshal(node, preparedJSONOptions)
	if err != nil {
		t.Fatal(err)
	}
	node["s"] = strings.Repeat("x", int(bundle.MaxPageBytes)-len(shell))
	if _, err := stage.validateLayer(node, occurrenceTemplate{}); err != nil {
		t.Fatalf("record at exact layer budget: %v", err)
	}
	node["s"] = node["s"].(string) + "x"
	if _, err := stage.validateLayer(node, occurrenceTemplate{}); !errors.Is(err, kiwi.ErrLimit) {
		t.Fatalf("record over layer budget: %v", err)
	}
	stage.offset = maxStageBytes
	if _, err := stage.validateLayer(map[string]any{"s": "x"}, occurrenceTemplate{Layer: map[string]any{"s": "x"}}); !errors.Is(err, kiwi.ErrLimit) {
		t.Fatalf("reusable template over physical budget: %v", err)
	}
	if _, err := stage.validateLayer(map[string]any{"invalid": float32(math.Inf(1))}, occurrenceTemplate{}); err == nil {
		t.Fatal("accepted a layer the prepared writer cannot encode")
	}
}

func assertAdmissionMatchesReadableScene(t *testing.T, doc *figcodec.Document, root figcodec.ID, readable *sceneProjection) {
	t.Helper()
	stage := testProjectionStage(t)
	stage.admissionOnly = true
	checked, err := projectScene(t.Context(), doc, stage, true, false, root)
	if err != nil {
		t.Fatal(err)
	}
	if len(checked.nodes) != len(readable.nodes) || len(checked.staged) != len(readable.staged) ||
		stage.logicalBytes != readable.stage.logicalBytes || checked.diagnostics != readable.diagnostics {
		t.Fatal("admission changed the scope, logical budget or diagnostics")
	}
	var discarded int
	for id, original := range readable.staged {
		got, found := checked.staged[id]
		if !found || original.source != got.source || original.template != got.template || !reflect.DeepEqual(original.placement, got.placement) {
			t.Fatalf("admission changed the staged placement %s", id)
		}
		if !got.template {
			if original.storedSize == 0 || got.storedSize != 0 {
				t.Fatalf("readable scene lost its payload or admission wrote an unused one for %s", id)
			}
			discarded++
			continue
		}
		want, err := readable.stage.readTemplate(original.stageRecord)
		if err != nil {
			t.Fatal(err)
		}
		template, err := stage.readTemplate(got.stageRecord)
		if err != nil || !reflect.DeepEqual(want, template) {
			t.Fatalf("admission lost reusable template %s: %v", id, err)
		}
	}
	if discarded == 0 {
		t.Fatal("fixture did not exercise admission-only terminal layers")
	}
}
