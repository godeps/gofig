package design

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
)

// AppearanceExtension is the versioned, independently editable appearance
// record. Older engines can preserve the extension but must reject a
// projection they cannot interpret.
const AppearanceExtension = "gofig.appearance/v1"

// Appearance describes the native layer's local appearance. Nil Opacity is
// fully opaque; Hidden is false by default. ClipContent is rectangular frame
// clipping. Bitmap coordinates are normalized x, y, width, height.
type Appearance struct {
	Hidden      bool        `json:"hidden,omitempty"`
	Opacity     *float32    `json:"opacity,omitempty"`
	Radius      float32     `json:"radius,omitempty"`
	ClipContent bool        `json:"clipContent,omitempty"`
	ImageMode   string      `json:"imageMode,omitempty"`
	Crop        *[4]float32 `json:"crop,omitempty"`
}

func unit(v float32) bool { return finite(v) && v >= 0 && v <= 1 }

func checkAppearance(n Node, a Appearance) error {
	if a == (Appearance{}) {
		return nil
	}
	if n.Type == "PAGE" || n.Type == "FIG_RECORD" {
		return errors.New("appearance requires an independently editable layer")
	}
	if a.Opacity != nil && !unit(*a.Opacity) {
		return errors.New("invalid layer opacity")
	}
	if !finite(a.Radius) || a.Radius < 0 || a.Radius > 1e7 {
		return errors.New("invalid corner radius")
	}
	if a.Radius != 0 && (n.Type != "FRAME" && n.Type != "RECTANGLE" || n.Image != "") {
		return errors.New("radius requires a solid rectangular shape")
	}
	if a.ClipContent && (n.Type != "FRAME" || a.Radius != 0) {
		return errors.New("clip requires a rectangular frame")
	}
	if a.ImageMode != "" || a.Crop != nil {
		if n.Type != "RECTANGLE" || n.Image == "" {
			return errors.New("image placement requires a bitmap rectangle")
		}
		switch a.ImageMode {
		case "", "cover", "contain", "stretch":
			if a.Crop != nil {
				return errors.New("crop coordinates require crop mode")
			}
		case "crop":
			if a.Crop == nil {
				return errors.New("crop coordinates required")
			}
			x, y, w, h := a.Crop[0], a.Crop[1], a.Crop[2], a.Crop[3]
			if !unit(x) || !unit(y) || !unit(w) || !unit(h) || w == 0 || h == 0 || x+w > 1 || y+h > 1 {
				return errors.New("invalid normalized image crop")
			}
		default:
			return errors.New("unknown image placement")
		}
	}
	return nil
}

// Appearance reads and validates the typed extension without exposing the
// underlying JSON value. Missing appearance has the zero/default value.
func (n Node) Appearance() (Appearance, error) {
	var a Appearance
	raw, ok := n.Extensions[AppearanceExtension]
	if !ok {
		return a, nil
	}
	if len(raw) > 4096 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return a, errors.New("invalid appearance record")
	}
	if err := json.Unmarshal(raw, &a, json.RejectUnknownMembers(true)); err != nil {
		return a, err
	}
	if err := checkAppearance(n, a); err != nil {
		return a, fmt.Errorf("appearance on %s: %w", n.ID, err)
	}
	return a, nil
}

// SetAppearance replaces the typed extension on a node value, leaving
// other extensions intact. The document's Add or Update validates it again.
func (n *Node) SetAppearance(a Appearance) error {
	if n == nil {
		return errors.New("node required")
	}
	if err := checkAppearance(*n, a); err != nil {
		return err
	}
	ex := maps.Clone(n.Extensions)
	if a == (Appearance{}) {
		delete(ex, AppearanceExtension)
		if len(ex) == 0 {
			ex = nil
		}
		n.Extensions = ex
		return nil
	}
	raw, err := json.Marshal(a, json.Deterministic(true))
	if err != nil {
		return err
	}
	if ex == nil {
		ex = map[string]jsontext.Value{}
	}
	ex[AppearanceExtension] = jsontext.Value(raw)
	n.Extensions = ex
	return nil
}

// SetAppearance edits independent native data. Source-backed FIG records
// keep their original codec path rather than implicitly accepting overrides.
func (d *Document) SetAppearance(id string, a Appearance) error {
	if d == nil || d.HasCompatibility() {
		return errors.New("appearance requires an independent native document")
	}
	n, ok := d.Node(id)
	if !ok {
		return errors.New("node not found")
	}
	if err := n.SetAppearance(a); err != nil {
		return err
	}
	return d.Update(n)
}
