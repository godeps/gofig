// Package textshape provides bounded, opt-in OpenType shaping for the
// software renderer. It uses go-text's HarfBuzz implementation and never
// downloads fonts or replaces unsupported text with a bitmap screenshot.
package textshape

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"

	"github.com/go-text/typesetting/font"
	ot "github.com/go-text/typesetting/font/opentype"
	"github.com/go-text/typesetting/font/opentype/tables"
)

var ErrUnsupported = errors.New("text shaping: unsupported text or font semantics")
var ErrMissingGlyph = errors.New("text shaping: missing glyph")

type axisRange struct{ min, max float32 }
type entry struct {
	font        *font.Font
	description font.Description
	axes        map[uint32]axisRange
}

// Catalog owns immutable parsed fonts. Each Layout call allocates private
// font faces and variation state, so independent calls may run concurrently.
type Catalog struct{ faces []entry }

// Open reads operator-provisioned local OpenType files and collections.
// Limits are 32 faces, 128 MiB per file and 256 MiB in total.
func Open(paths ...string) (*Catalog, error) {
	if len(paths) == 0 || len(paths) > 32 {
		return nil, errors.New("explicit font files required")
	}
	c := &Catalog{}
	var total int64
	seen := map[string]bool{}
	for _, path := range paths {
		if !filepath.IsAbs(path) || seen[path] {
			return nil, errors.New("invalid or duplicate font path")
		}
		seen[path] = true
		info, err := os.Stat(path)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() || info.Size() < 12 || info.Size() > 128<<20 || total+info.Size() > 256<<20 {
			return nil, errors.New("font byte budget exceeded")
		}
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		raw, err := io.ReadAll(io.LimitReader(f, info.Size()+1))
		f.Close()
		if err != nil || int64(len(raw)) != info.Size() {
			return nil, errors.New("font size changed during load")
		}
		total += info.Size()
		loaders, err := ot.NewLoaders(bytes.NewReader(raw))
		if err != nil {
			return nil, err
		}
		if len(loaders) == 0 || len(c.faces)+len(loaders) > 32 {
			return nil, errors.New("font face budget exceeded")
		}
		for _, loader := range loaders {
			ft, err := font.NewFont(loader)
			if err != nil {
				return nil, err
			}
			e := entry{font: ft, description: ft.Describe(), axes: map[uint32]axisRange{}}
			tag := ot.MustNewTag("fvar")
			if loader.HasTable(tag) {
				b, err := loader.RawTable(tag)
				if err != nil {
					return nil, err
				}
				fvar, _, err := tables.ParseFvar(b)
				if err != nil {
					return nil, err
				}
				for _, a := range fvar.Axis {
					e.axes[uint32(a.Tag)] = axisRange{float32(a.Minimum), float32(a.Maximum)}
				}
			}
			c.faces = append(c.faces, e)
		}
	}
	return c, nil
}

type candidate struct {
	face   *font.Face
	family string
	score  float64
}
type fontStyle struct {
	family string
	weight uint16
	italic bool
	axes   map[uint32]float32
}

func (c *Catalog) candidates(style fontStyle) ([]candidate, error) {
	var out []candidate
	want := font.NormalizeFamily(style.family)
	weight := float64(style.weight)
	if weight == 0 {
		weight = 400
	}
	wght := uint32(ot.MustNewTag("wght"))
	for _, e := range c.faces {
		var variations []font.Variation
		ok := true
		for tag, value := range style.axes {
			r, exists := e.axes[tag]
			if !exists || value < r.min || value > r.max {
				ok = false
				break
			}
			variations = append(variations, font.Variation{Tag: ot.Tag(tag), Value: value})
		}
		if !ok {
			continue
		}
		actual := float64(e.description.Aspect.Weight)
		if r, has := e.axes[wght]; has {
			if value, explicit := style.axes[wght]; explicit {
				actual = float64(value)
			} else {
				v := float32(max(float64(r.min), min(float64(r.max), weight)))
				variations = append(variations, font.Variation{Tag: ot.Tag(wght), Value: v})
				actual = float64(v)
			}
		}
		score := math.Abs(actual - weight)
		if (e.description.Aspect.Style == font.StyleItalic) != style.italic {
			score += 1000
		}
		if want != "" && font.NormalizeFamily(e.description.Family) != want {
			score += 10000
		}
		slices.SortFunc(variations, func(a, b font.Variation) int {
			if a.Tag < b.Tag {
				return -1
			}
			if a.Tag > b.Tag {
				return 1
			}
			return 0
		})
		f := font.NewFace(e.font)
		f.SetVariations(variations)
		out = append(out, candidate{face: f, family: e.description.Family, score: score})
	}
	slices.SortStableFunc(out, func(a, b candidate) int {
		if a.score < b.score {
			return -1
		}
		if a.score > b.score {
			return 1
		}
		return 0
	})
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: no installed face supports requested variation axes", ErrUnsupported)
	}
	return out, nil
}
