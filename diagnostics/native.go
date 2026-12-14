// Package diagnostics provides deterministic, read-only design quality
// checks. Findings are suggestions, not a judgement of visual aesthetics.
package diagnostics

import (
	"bytes"
	"context"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"strings"

	"github.com/godeps/gofig/design"
	"github.com/godeps/gofig/render/fontfallback"
	"github.com/godeps/gofig/render/textlayout"
	_ "golang.org/x/image/webp"
)

type Options struct {
	Fonts       *fontfallback.Catalog
	MinFontSize float32
	MaxFindings int
}

type Finding struct {
	NodeID  string `json:"nodeId"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

type Report struct {
	Scope           string    `json:"scope"`
	CheckedNodes    int       `json:"checkedNodes"`
	SkippedImported int       `json:"skippedImported"`
	SkippedText     int       `json:"skippedText"`
	Findings        []Finding `json:"findings"`
	Truncated       bool      `json:"truncated"`
}

// AnalyzeNative checks independently editable native nodes. Imported FIG
// records are explicitly excluded because their projected geometry and
// typography may depend on unsupported source semantics. A missing font
// catalog or unsupported text size is reported as an unchecked text layer.
// Overlap, contrast, complex layout and aesthetic judgement are outside
// this version's scope.
func AnalyzeNative(ctx context.Context, d *design.Document, o Options) (Report, error) {
	report := Report{Scope: "independent-native-nodes/v1", Findings: []Finding{}}
	if d == nil {
		return report, errors.New("document required")
	}
	if o.MaxFindings == 0 {
		o.MaxFindings = 1000
	}
	if o.MaxFindings < 1 || o.MaxFindings > 10000 || o.MinFontSize < 0 || math.IsNaN(float64(o.MinFontSize)) || math.IsInf(float64(o.MinFontSize), 0) {
		return report, errors.New("invalid diagnostics options")
	}
	if err := d.Validate(ctx); err != nil {
		return report, err
	}
	add := func(n design.Node, code, message string) {
		if len(report.Findings) >= o.MaxFindings {
			report.Truncated = true
			return
		}
		report.Findings = append(report.Findings, Finding{NodeID: n.ID, Code: code, Message: message})
	}
	imported := func(n design.Node) bool {
		return n.Extensions["figOrigin"] != nil || n.Extensions["figSynthetic"] != nil || n.Type == "FIG_RECORD"
	}
	sizes := map[string]image.Point{}
	for _, n := range d.Nodes() {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		if imported(n) {
			report.SkippedImported++
			continue
		}
		if n.Type == "PAGE" {
			continue
		}
		report.CheckedNodes++
		if n.Type != "GROUP" && (n.Width == 0 || n.Height == 0) {
			add(n, "zero_size", "Layer has a zero width or height.")
		}
		if parent, ok := d.Node(n.Parent); ok && parent.Type == "FRAME" && !imported(parent) {
			if n.X < 0 || n.Y < 0 || float64(n.X)+float64(n.Width) > float64(parent.Width) || float64(n.Y)+float64(n.Height) > float64(parent.Height) {
				add(n, "outside_parent", "Layer extends outside its parent frame; verify that this is intentional.")
			}
		}
		if n.Image != "" {
			s, ok := sizes[n.Image]
			if !ok {
				b, found := d.Asset(n.Image)
				if !found {
					return report, errors.New("missing image")
				}
				cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
				if err != nil {
					return report, err
				}
				s = image.Pt(cfg.Width, cfg.Height)
				sizes[n.Image] = s
			}
			if float64(s.X) < float64(n.Width) || float64(s.Y) < float64(n.Height) {
				add(n, "image_upscale", "The bitmap has fewer pixels than the layer size at 1x; inspect output sharpness.")
			}
		}
		if n.Type != "TEXT" || strings.TrimSpace(n.Text) == "" {
			continue
		}
		if o.MinFontSize > 0 && n.FontSize < o.MinFontSize {
			add(n, "small_text", "Font size is below the requested design minimum.")
		}
		if o.Fonts == nil || n.FontStyle != "Regular" || n.Width < 8 || n.Height < 8 || n.Width > 8192 || n.Height > 8192 || n.FontSize < 8 || n.FontSize > 130 || len(n.Text) > 8192 {
			report.SkippedText++
			continue
		}
		if !o.Fonts.HasInstalledFamily(n.Font) {
			add(n, "font_unavailable", "Requested font family is unavailable in the supplied catalog.")
			report.SkippedText++
			continue
		}
		missing := false
		for _, line := range strings.Split(n.Text, "\n") {
			if _, err := o.Fonts.MeasureLine(line, float64(n.FontSize), n.Font); err != nil {
				missing = true
				break
			}
		}
		if missing {
			add(n, "text_measurement_unavailable", "Text cannot be measured using the supplied fonts.")
			report.SkippedText++
			continue
		}
		fit, err := textlayout.Layout(o.Fonts, textlayout.Constraints{Text: n.Text, FontFamily: n.Font, FontSize: float64(n.FontSize), MinFontSize: float64(n.FontSize), Width: int(math.Round(float64(n.Width))), Height: int(math.Round(float64(n.Height))), Policy: textlayout.WrapOnly})
		if errors.Is(err, textlayout.ErrOverflow) && !fit.Fits {
			add(n, "text_overflow", "Text exceeds the layer at its current font size under the pure Go wrap policy.")
		}
		if err != nil && !errors.Is(err, textlayout.ErrOverflow) {
			report.SkippedText++
		}
	}
	return report, ctx.Err()
}
