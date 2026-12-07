//go:build gofig_native && cgo

package canvas

import (
	"encoding/json/v2"
	"math"
	"os"
	"path/filepath"
	"testing"

	figrender "github.com/godeps/gofig/render"
)

func TestReflectedLayerToolCoordinates(t *testing.T) {
	font, err := filepath.Abs("../testdata/fonts/InterVariable.ttf")
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	defer renderer.Close()
	backends := map[string]Backend{"go": Native{Renderer: renderer, Font: "Inter"}}
	if worker := os.Getenv("GOFIG_TEST_TS_WORKER"); worker != "" {
		backends["ts"] = Local{Executable: worker}
	}
	for name, backend := range backends {
		t.Run(name, func(t *testing.T) {
			s, _, err := backend.Open(t.Context(), Spec{RunID: "coordinates", OutputDir: t.TempDir(), MaxSteps: 24})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			tool := func(name string, args map[string]any) map[string]any {
				t.Helper()
				raw, err := json.Marshal(args)
				if err != nil {
					t.Fatal(err)
				}
				reply := nativeCall(t, s, Command{Action: "tool", Name: name, Args: raw})
				var result map[string]any
				if err := json.Unmarshal([]byte(reply.Text), &result); err != nil || result["error"] != nil {
					t.Fatalf("%s: %v %s", name, err, reply.Text)
				}
				return result
			}
			layer := tool("render", map[string]any{"jsx": `<Rectangle name="Turned" x={41} y={57} w={80} h={22} rotate={33} flipX bg="#fb1122"/>`})["id"]
			for _, step := range []struct {
				change map[string]any
				x, y   float64
			}{
				{nil, 41, 57},
				{map[string]any{"x": 85, "width": 133, "height": 45}, -25.01721448, 69.57764596},
				{map[string]any{"height": 53}, -22.83865834, 68.93232823},
				{map[string]any{"y": -14}, -22.83865834, 17.94326588},
			} {
				if step.change != nil {
					step.change["id"] = layer
					tool("update_node", step.change)
				}
				props := tool("get_node", map[string]any{"id": layer})
				code := tool("get_jsx", map[string]any{"id": layer})["jsx"].(string)
				export, err := parseDesignJSX(code)
				if err != nil {
					t.Fatal(err)
				}
				for _, actual := range []map[string]any{props, export.props} {
					x, _ := actual["x"].(float64)
					y, _ := actual["y"].(float64)
					if math.Abs(x-step.x) > .0001 || math.Abs(y-step.y) > .0001 {
						t.Fatalf("变换后坐标 (%v,%v), 期望 (%v,%v)", x, y, step.x, step.y)
					}
				}
			}
		})
	}
}
