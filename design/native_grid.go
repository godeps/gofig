package design

import (
	"errors"

	"github.com/godeps/gofig/codec"
)

// GridTrack specifies a fixed length, flexible fraction or content-sized
// track. IntrinsicMin is available on flexible tracks.
type GridTrack struct {
	Sizing       string  `json:"sizing"`
	Value        float32 `json:"value,omitempty"`
	IntrinsicMin bool    `json:"intrinsicMin,omitempty"`
}

// Grid declares explicit rows and columns. Grid width is fixed; height
// may be fixed or content-sized. No implicit tracks are created.
type Grid struct {
	Columns   []GridTrack `json:"columns"`
	Rows      []GridTrack `json:"rows"`
	ColumnGap float32     `json:"columnGap,omitempty"`
	RowGap    float32     `json:"rowGap,omitempty"`
	Padding   [4]float32  `json:"padding,omitempty"`
	HugHeight bool        `json:"hugHeight,omitempty"`
}

// GridCell contains 1-based anchors (zero means automatic placement).
// A zero span has the same meaning as one.
type GridCell struct {
	Column     int `json:"column,omitempty"`
	Row        int `json:"row,omitempty"`
	ColumnSpan int `json:"columnSpan,omitempty"`
	RowSpan    int `json:"rowSpan,omitempty"`
}

func (g Grid) CodecLayout() codec.GridLayout {
	tracks := func(values []GridTrack) []codec.GridTrack {
		result := make([]codec.GridTrack, len(values))
		for i, t := range values {
			result[i] = codec.GridTrack{Sizing: t.Sizing, Value: t.Value, IntrinsicMin: t.IntrinsicMin}
		}
		return result
	}
	return codec.GridLayout{Columns: tracks(g.Columns), Rows: tracks(g.Rows), ColumnGap: g.ColumnGap, RowGap: g.RowGap, Padding: g.Padding, HugHeight: g.HugHeight}
}
func (c GridCell) CodecCell() codec.GridCell {
	return codec.GridCell{Column: c.Column, Row: c.Row, ColumnSpan: c.ColumnSpan, RowSpan: c.RowSpan}
}

func checkGrid(n Node, l NativeLayout) error {
	if l.Cell != nil {
		if l.Absolute {
			return errors.New("absolute child cannot have grid cell")
		}
		c := l.Cell
		for _, v := range []int{c.Column, c.Row, c.ColumnSpan, c.RowSpan} {
			if v < 0 || v > codec.GridTrackLimit {
				return errors.New("invalid grid cell")
			}
		}
	}
	if l.Grid == nil {
		return nil
	}
	if n.Type != "FRAME" || l.Stack != nil {
		return errors.New("grid requires FRAME without stack")
	}
	g := l.Grid
	cols, rows := len(g.Columns), len(g.Rows)
	if cols == 0 || rows == 0 || cols > codec.GridTrackLimit || rows > codec.GridTrackLimit || cols > (1<<16)/rows || !layoutLength(g.ColumnGap) || !layoutLength(g.RowGap) {
		return errors.New("invalid grid tracks or gaps")
	}
	for _, p := range g.Padding {
		if !layoutLength(p) {
			return errors.New("invalid grid padding")
		}
	}
	for i, tracks := range [][]GridTrack{g.Columns, g.Rows} {
		for _, t := range tracks {
			if !layoutLength(t.Value) || t.IntrinsicMin && t.Sizing != "FLEX" {
				return errors.New("invalid grid track")
			}
			switch t.Sizing {
			case "FIXED":
			case "FLEX":
				if t.Value <= 0 || i == 1 && g.HugHeight {
					return errors.New("invalid flexible grid track")
				}
			case "HUG":
				if t.Value != 0 {
					return errors.New("invalid hug grid track")
				}
			default:
				return errors.New("unknown grid sizing")
			}
		}
	}
	return nil
}
