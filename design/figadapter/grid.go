package figadapter

import (
	"errors"
	"fmt"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/design"
)

func nativeGrid(g codec.GridLayout) *design.Grid {
	tracks := func(values []codec.GridTrack) []design.GridTrack {
		out := make([]design.GridTrack, len(values))
		for i, t := range values {
			out[i] = design.GridTrack{Sizing: t.Sizing, Value: t.Value, IntrinsicMin: t.IntrinsicMin}
		}
		return out
	}
	return &design.Grid{Columns: tracks(g.Columns), Rows: tracks(g.Rows), ColumnGap: g.ColumnGap, RowGap: g.RowGap, Padding: g.Padding, HugHeight: g.HugHeight}
}

func applyGridItem(l *design.NativeLayout, item codec.GridItemRecord) error {
	for i, align := range item.Alignment {
		anchor := item.Cell.Column
		if i == 1 {
			anchor = item.Cell.Row
		}
		if align != "MIN" && !((align == "" || align == "AUTO") && anchor > 0) {
			return fmt.Errorf("independent grid does not map %q cell alignment", align)
		}
	}
	l.Cell = &design.GridCell{Column: item.Cell.Column, Row: item.Cell.Row, ColumnSpan: item.Cell.ColumnSpan, RowSpan: item.Cell.RowSpan}
	l.Grow = 0
	if item.Fill[0] {
		l.Grow = 1
	}
	l.Stretch = item.Fill[1]
	l.AlignSelf = ""
	if l.Absolute {
		return errors.New("absolute grid child must not declare cell")
	}
	return nil
}

func literalGridRecord(field string, value any) bool {
	guid := func(v any) bool {
		row, ok := v.(map[string]any)
		if !ok || !onlyKeys(row, "sessionID", "localID") {
			return false
		}
		_, ok = codec.ComponentPropertyID(row)
		return ok
	}
	switch field {
	case "gridColumnGap", "gridRowGap":
		_, ok := value.(float32)
		return ok
	case "gridAutoTracks":
		return value == "NONE"
	case "gridColumnAnchor", "gridRowAnchor":
		return guid(value)
	case "gridColumnSpan", "gridRowSpan":
		_, ok := value.(uint32)
		return ok
	case "gridChildHorizontalAlign", "gridChildVerticalAlign":
		return value == "MIN" || value == "AUTO"
	}
	row, ok := value.(map[string]any)
	if !ok || !onlyKeys(row, "entries") {
		return false
	}
	entries, ok := row["entries"].([]any)
	if !ok || len(entries) > codec.GridTrackLimit {
		return false
	}
	for _, entry := range entries {
		m, ok := entry.(map[string]any)
		if !ok || !guid(m["id"]) {
			return false
		}
		switch field {
		case "gridColumns", "gridRows":
			if !onlyKeys(m, "id", "position") {
				return false
			}
			if _, ok = m["position"].(string); !ok {
				return false
			}
		case "gridColumnsSizing", "gridRowsSizing":
			if !onlyKeys(m, "id", "trackSize") {
				return false
			}
			track, ok := m["trackSize"].(map[string]any)
			if !ok || !onlyKeys(track, "minSizing", "maxSizing") {
				return false
			}
			for _, key := range []string{"minSizing", "maxSizing"} {
				size, ok := track[key].(map[string]any)
				if !ok || !onlyKeys(size, "type", "value") {
					return false
				}
			}
		default:
			return false
		}
	}
	return true
}
