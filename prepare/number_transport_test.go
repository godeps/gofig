package prepare

import (
	"bytes"
	"compress/gzip"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestPreparedNumbersPreserveFIGFloat32InTheBrowser(t *testing.T) {
	scale := float32(2.0 / 3)
	y := float32(12.092)
	layer := map[string]any{
		"id": "1:1", "type": "TEXT", "componentScale": scale,
		"source":            sourceRecord{FIG: sourceFIG{UniformScaleFactor: &scale}},
		"derivedTextGlyphs": []map[string]any{{"y": y}},
	}
	stage := testProjectionStage(t)
	staged, err := stage.write(layer, occurrenceTemplate{})
	if err != nil {
		t.Fatal(err)
	}
	template, err := stage.write(layer, occurrenceTemplate{Layer: layer})
	if err != nil {
		t.Fatal(err)
	}
	for mode, value := range map[string]any{"memory": layer, "staged": staged, "template": template} {
		t.Run(mode, func(t *testing.T) {
			writer := preparedWriter{ctx: t.Context(), directory: t.TempDir(), ids: make(map[string]bool), large: true}
			if _, err := writer.writeChunks([]preparedEntry{{"1:1", value}}); err != nil {
				t.Fatal(err)
			}
			packed, err := os.ReadFile(filepath.Join(writer.directory, writer.objects[0].Path))
			if err != nil {
				t.Fatal(err)
			}
			reader, err := gzip.NewReader(bytes.NewReader(packed))
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close()
			var chunk struct {
				Nodes [][2]jsontext.Value `json:"nodes"`
			}
			if err := json.UnmarshalRead(reader, &chunk); err != nil {
				t.Fatal(err)
			}
			var decoded struct {
				Scale  float64 `json:"componentScale"`
				Source struct {
					FIG struct {
						Scale float64 `json:"uniformScaleFactor"`
					} `json:"fig"`
				} `json:"source"`
				Glyphs []struct {
					Y float64 `json:"y"`
				} `json:"derivedTextGlyphs"`
			}
			if len(chunk.Nodes) != 1 {
				t.Fatalf("期望一个文字图层，实际 %d", len(chunk.Nodes))
			}
			if err := json.Unmarshal(chunk.Nodes[0][1], &decoded); err != nil {
				t.Fatal(err)
			}
			if decoded.Scale != float64(scale) || decoded.Source.FIG.Scale != float64(scale) ||
				len(decoded.Glyphs) != 1 || decoded.Glyphs[0].Y != float64(y) {
				t.Fatalf("准备包没有完整保留源 float32 数值: %+v", decoded)
			}
		})
	}
}

func TestPreparedFloat32KeepsZeroAndRejectsNonFiniteNumbers(t *testing.T) {
	for _, value := range []float32{0, math.MaxFloat32, -math.SmallestNonzeroFloat32} {
		data, err := json.Marshal(value, preparedJSONOptions)
		var number float64
		if err != nil || json.Unmarshal(data, &number) != nil || number != float64(value) {
			t.Fatalf("float32 %g 编码为 %s: %v", value, data, err)
		}
	}
	negativeZero, err := json.Marshal(float32(math.Copysign(0, -1)), preparedJSONOptions)
	if err != nil || string(negativeZero) != `{"$openPencilType":"openpencil/number","value":"-0"}` {
		t.Fatalf("未保留负零: %s, %v", negativeZero, err)
	}
	for _, value := range []float32{float32(math.NaN()), float32(math.Inf(-1)), float32(math.Inf(1))} {
		if _, err := json.Marshal(value, preparedJSONOptions); err == nil {
			t.Fatalf("不应把非有限值 %v 写成字符串", value)
		}
	}
}
