package canvas

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	figcodec "github.com/godeps/gofig/codec"
)

type nativeJSXGrid struct {
	layout figcodec.GridLayout
	items  map[figcodec.ID]figcodec.GridItemRecord
}

func (e *nativeJSXExport) readGrid(id figcodec.ID) (nativeJSXGrid, error) {
	if grid, ok := e.grids[id]; ok {
		return grid, nil
	}
	layout, items, err := e.session.doc.GridRecords(e.session.ctx, id)
	if err != nil {
		return nativeJSXGrid{}, fmt.Errorf("JSX export cannot reproduce the native grid: %w", err)
	}
	grid := nativeJSXGrid{layout: layout, items: items}
	if e.grids == nil {
		e.grids = make(map[figcodec.ID]nativeJSXGrid)
	}
	e.grids[id] = grid
	return grid, nil
}

func (e *nativeJSXExport) gridProps(node figcodec.Node) error {
	grid, err := e.readGrid(node.ID)
	if err != nil {
		return err
	}
	out := &e.out
	out.boolAttr("grid", true)
	out.attr("columns", formatDesignGridTracks(grid.layout.Columns))
	out.attr("rows", formatDesignGridTracks(grid.layout.Rows))
	if grid.layout.ColumnGap != 0 {
		out.numAttr("columnGap", grid.layout.ColumnGap)
	}
	if grid.layout.RowGap != 0 {
		out.numAttr("rowGap", grid.layout.RowGap)
	}
	nativeJSXPaddingProps(out, node.Stack.Padding)
	return out.err
}

func (e *nativeJSXExport) gridChildProps(parent figcodec.ID, node figcodec.Node) ([2]bool, error) {
	var fill [2]bool
	grid, err := e.readGrid(parent)
	if err != nil {
		return fill, err
	}
	item, found := grid.items[node.ID]
	if !found {
		return fill, errors.New("JSX export requires the grid child's saved placement.")
	}
	cell := item.Cell
	if node.LayoutAbsolute {
		if cell != (figcodec.GridCell{ColumnSpan: 1, RowSpan: 1}) {
			return fill, errors.New("JSX export cannot reproduce grid placement on an absolute child.")
		}
		return fill, nil
	}
	for i, start := range [...]int{cell.Column, cell.Row} {
		align := item.Alignment[i]
		atStart := align == "MIN" || start != 0 && (align == "" || align == "AUTO")
		if !atStart {
			return fill, errors.New("JSX export cannot reproduce the grid child's saved alignment.")
		}
	}
	if cell.Column+cell.ColumnSpan > len(grid.layout.Columns)+1 || cell.Row+cell.RowSpan > len(grid.layout.Rows)+1 {
		return fill, errors.New("JSX export found a grid child's anchor and span outside its tracks.")
	}
	singleAxis := (cell.Column == 0) != (cell.Row == 0)
	autoSpan := cell.Column == 0 && cell.Row == 0 && (cell.ColumnSpan > 1 || cell.RowSpan > 1)
	if singleAxis || autoSpan {
		return fill, errors.New("JSX export cannot reproduce the native grid child's automatic anchor with a span or an explicit anchor on the other axis.")
	}
	for _, prop := range [...]struct {
		name       string
		value, min int
	}{
		{name: "colStart", value: cell.Column},
		{name: "rowStart", value: cell.Row},
		{name: "colSpan", value: cell.ColumnSpan, min: 1},
		{name: "rowSpan", value: cell.RowSpan, min: 1},
	} {
		if prop.value > prop.min {
			e.out.numAttr(prop.name, float32(prop.value))
		}
	}
	return item.Fill, e.out.err
}

func formatDesignGridTracks(tracks []figcodec.GridTrack) string {
	parts := make([]string, len(tracks))
	for i, track := range tracks {
		switch track.Sizing {
		case "FIXED":
			parts[i] = strconv.FormatFloat(float64(track.Value), 'f', -1, 32) + "px"
		case "FLEX":
			parts[i] = strconv.FormatFloat(float64(track.Value), 'f', -1, 32) + "fr"
		case "HUG":
			parts[i] = "auto"
		}
	}
	return strings.Join(parts, " ")
}
