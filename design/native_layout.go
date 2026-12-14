package design

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/render"
)

// LayoutExtension stores editable, portable auto layout.
const LayoutExtension = "gofig.layout/v1"

type Stack struct {
	Direction       string     `json:"direction"` // HORIZONTAL or VERTICAL
	Gap             float32    `json:"gap,omitempty"`
	Padding         [4]float32 `json:"padding,omitempty"` // top, right, bottom, left
	Justify         string     `json:"justify,omitempty"` // MIN, CENTER, MAX, SPACE_BETWEEN
	Align           string     `json:"align,omitempty"`   // MIN, CENTER, MAX
	HugWidth        bool       `json:"hugWidth,omitempty"`
	HugHeight       bool       `json:"hugHeight,omitempty"`
	Wrap            bool       `json:"wrap,omitempty"`
	CrossGap        float32    `json:"crossGap,omitempty"`
	DistributeLines bool       `json:"distributeLines,omitempty"`
	RTL             bool       `json:"rtl,omitempty"`
}

// NativeLayout declares both container and child layout behavior. Grow uses
// zero basis on the parent's main axis; Stretch fills its cross axis.
// Container children must retain their own independent dimensions.
type NativeLayout struct {
	Stack     *Stack    `json:"stack,omitempty"`
	Grid      *Grid     `json:"grid,omitempty"`
	Cell      *GridCell `json:"cell,omitempty"`
	Absolute  bool      `json:"absolute,omitempty"`
	Grow      float32   `json:"grow,omitempty"`
	Stretch   bool      `json:"stretch,omitempty"`
	AlignSelf string    `json:"alignSelf,omitempty"`
}

func layoutLength(v float32) bool { return finite(v) && v >= 0 && v <= 10_000_000 }

func checkNativeLayout(n Node, l NativeLayout) error {
	if l == (NativeLayout{}) {
		return nil
	}
	if n.Type == "PAGE" || n.Type == "FIG_RECORD" {
		return errors.New("layout requires an independent layer")
	}
	if !layoutLength(l.Grow) {
		return errors.New("invalid layout grow")
	}
	switch l.AlignSelf {
	case "", "MIN", "CENTER", "MAX":
	default:
		return errors.New("invalid child alignment")
	}
	if l.Absolute && (l.Grow != 0 || l.Stretch || l.AlignSelf != "") {
		return errors.New("absolute child cannot have flow sizing or alignment")
	}
	if l.Stretch && l.AlignSelf != "" {
		return errors.New("stretch conflicts with explicit child alignment")
	}
	if (l.Grow != 0 || l.Stretch) && (n.Type == "FRAME" || n.Type == "GROUP") {
		return errors.New("joint container fill sizing is not supported")
	}
	if err := checkGrid(n, l); err != nil {
		return err
	}
	if l.Stack == nil {
		return nil
	}
	s := l.Stack
	if n.Type != "FRAME" {
		return errors.New("stack layout requires FRAME")
	}
	switch s.Direction {
	case "HORIZONTAL", "VERTICAL":
	default:
		return errors.New("invalid stack direction")
	}
	if !layoutLength(s.Gap) || !layoutLength(s.CrossGap) {
		return errors.New("invalid stack gap")
	}
	if !s.Wrap && (s.CrossGap != 0 || s.DistributeLines) {
		return errors.New("cross gap and line distribution require wrapping")
	}
	if s.Wrap && (s.Direction == "HORIZONTAL" && s.HugWidth || s.Direction == "VERTICAL" && s.HugHeight) {
		return errors.New("wrapped stack requires fixed main-axis size")
	}
	for _, p := range s.Padding {
		if !layoutLength(p) {
			return errors.New("invalid stack padding")
		}
	}
	switch s.Justify {
	case "", "MIN", "CENTER", "MAX", "SPACE_BETWEEN":
	default:
		return errors.New("invalid main alignment")
	}
	if s.Justify == "SPACE_BETWEEN" && s.Gap != 0 {
		return errors.New("SPACE_BETWEEN uses automatic spacing")
	}
	switch s.Align {
	case "", "MIN", "CENTER", "MAX":
	default:
		return errors.New("invalid cross alignment")
	}
	return nil
}

func (n Node) NativeLayout() (NativeLayout, error) {
	var l NativeLayout
	raw, ok := n.Extensions[LayoutExtension]
	if !ok {
		return l, nil
	}
	if len(raw) > 256<<10 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return l, errors.New("invalid layout extension")
	}
	if err := json.Unmarshal(raw, &l, json.RejectUnknownMembers(true)); err != nil {
		return l, err
	}
	if err := checkNativeLayout(n, l); err != nil {
		return l, fmt.Errorf("layout on %s: %w", n.ID, err)
	}
	return l, nil
}

func (n *Node) SetNativeLayout(l NativeLayout) error {
	if n == nil {
		return errors.New("node required")
	}
	if err := checkNativeLayout(*n, l); err != nil {
		return err
	}
	ex := maps.Clone(n.Extensions)
	if l == (NativeLayout{}) {
		delete(ex, LayoutExtension)
		if len(ex) == 0 {
			ex = nil
		}
		n.Extensions = ex
		return nil
	}
	raw, err := json.Marshal(l, json.Deterministic(true))
	if err != nil {
		return err
	}
	if ex == nil {
		ex = map[string]jsontext.Value{}
	}
	ex[LayoutExtension] = jsontext.Value(raw)
	n.Extensions = ex
	return nil
}

func (d *Document) SetNativeLayout(ctx context.Context, id string, l NativeLayout) error {
	return d.editResource(ctx, id, func(n *Node) error { return n.SetNativeLayout(l) })
}

// ResolveLayout returns derived local geometry, leaving authored dimensions
// and positions untouched. Only changed records are returned. Nested fixed/
// hug stacks are evaluated bottom-up; leaf grow/stretch uses the parent box.
// Source-backed documents retain their FIG/Yoga path.
func (d *Document) ResolveLayout(ctx context.Context) (map[string]render.Layout, error) {
	if d == nil {
		return nil, errors.New("document required")
	}
	if d.HasCompatibility() {
		return nil, errors.New("layout requires independent native document")
	}
	// Fast path: old documents have no portable layout declarations.
	found := false
	for _, n := range d.nodes {
		if _, ok := n.Extensions[LayoutExtension]; ok {
			found = true
			break
		}
	}
	if !found {
		return nil, ctx.Err()
	}
	changed := map[string]render.Layout{}
	index := d.ChildIndex()
	var visit func(Node, int) (render.Layout, error)
	visit = func(n Node, depth int) (render.Layout, error) {
		if err := ctx.Err(); err != nil {
			return render.Layout{}, err
		}
		if depth > MaxDepth {
			return render.Layout{}, errors.New("layout depth exceeded")
		}
		local := render.Layout{X: n.X, Y: n.Y, Width: n.Width, Height: n.Height}
		l, err := n.NativeLayout()
		if err != nil {
			return local, err
		}
		children := index[n.ID]
		ids := make([]string, 0, len(children))
		items := make([]render.FlexItem, 0, len(children))
		var gridItems []codec.GridMeasureItem
		for _, child := range children {
			geometry, err := visit(child, depth+1)
			if err != nil {
				return local, err
			}
			cl, err := child.NativeLayout()
			if err != nil {
				return local, err
			}
			if l.Grid != nil {
				if cl.AlignSelf != "" || cl.Grow != 0 && cl.Grow != 1 || child.Type == "TEXT" && (cl.Grow != 0 || cl.Stretch) {
					return local, fmt.Errorf("unsupported grid child %s sizing", child.ID)
				}
				a, e := child.Appearance()
				if e != nil {
					return local, e
				}
				var cell codec.GridCell
				if cl.Cell != nil {
					cell = cl.Cell.CodecCell()
					for _, axis := range [][3]int{{cell.Column, cell.ColumnSpan, len(l.Grid.Columns)}, {cell.Row, cell.RowSpan, len(l.Grid.Rows)}} {
						span := max(1, axis[1])
						if span > axis[2] || axis[0] > axis[2]-span+1 {
							return local, fmt.Errorf("child %s grid anchor or span exceeds tracks", child.ID)
						}
					}
				}
				if a.Hidden || cl.Absolute {
					continue
				}
				ids = append(ids, child.ID)
				gridItems = append(gridItems, codec.GridMeasureItem{Width: geometry.Width, Height: geometry.Height, Cell: cell, Fill: [2]bool{cl.Grow == 1, cl.Stretch}})
				continue
			}
			if cl.Cell != nil {
				return local, fmt.Errorf("child %s requires grid parent", child.ID)
			}
			if l.Stack == nil {
				if cl.Absolute || cl.Grow != 0 || cl.Stretch || cl.AlignSelf != "" {
					return local, fmt.Errorf("child %s requires parent stack", child.ID)
				}
				continue
			}
			a, err := child.Appearance()
			if err != nil {
				return local, err
			}
			if a.Hidden || cl.Absolute {
				continue
			}
			align := cl.AlignSelf
			if cl.Stretch {
				align = "STRETCH"
			}
			item := render.FlexItem{Width: geometry.Width, Height: geometry.Height, Grow: cl.Grow, Stretch: cl.Stretch, AlignSelf: align}
			if cl.Grow > 0 {
				item.AutoWidth = l.Stack.Direction == "HORIZONTAL"
				item.AutoHeight = !item.AutoWidth
			}
			ids = append(ids, child.ID)
			items = append(items, item)
		}
		if l.Grid != nil {
			root, positions, e := codec.MeasureGridLayout(ctx, n.Width, n.Height, l.Grid.CodecLayout(), gridItems)
			if e != nil {
				return local, fmt.Errorf("grid %s: %w", n.ID, e)
			}
			local.Width, local.Height = root.Width, root.Height
			for i, id := range ids {
				changed[id] = positions[i]
			}
		}
		if l.Stack != nil {
			s := l.Stack
			direction := render.Row
			if s.Direction == "VERTICAL" {
				direction = render.Column
			}
			root, positions, err := render.MeasurePortableFlex(ctx, render.FlexFrame{Direction: direction, Width: n.Width, Height: n.Height, Gap: s.Gap, Padding: s.Padding, Justify: s.Justify, Align: s.Align, HugWidth: s.HugWidth, HugHeight: s.HugHeight, Wrap: s.Wrap, CrossGap: s.CrossGap, DistributeLines: s.DistributeLines, RTL: s.RTL}, items)
			if err != nil {
				return local, fmt.Errorf("stack %s: %w", n.ID, err)
			}
			local.Width, local.Height = root.Width, root.Height
			for i, id := range ids {
				changed[id] = positions[i]
			}
		}
		if local.Width != n.Width || local.Height != n.Height {
			changed[n.ID] = local
		}
		return local, nil
	}
	for _, page := range index[""] {
		if _, err := visit(page, 0); err != nil {
			return nil, err
		}
	}
	return changed, ctx.Err()
}

// WithLayout applies a previously resolved local geometry to a node value.
func WithLayout(n Node, geometry map[string]render.Layout) Node {
	if g, ok := geometry[n.ID]; ok {
		n.X, n.Y, n.Width, n.Height = g.X, g.Y, g.Width, g.Height
	}
	return n
}
