package canvas

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"

	figcodec "github.com/godeps/gofig/codec"
)

// 轨道语法与 design/packages/scene-graph/src/css/grid.ts 的可表示静态子集一致。
// Copyright (c) 2026 Danila Poyarkov and OpenPencil contributors。
// 本仓的 OpenPencil 导入版本为 05bd7c6b0329ffaca387240ba9a82dbdc26bdf0a，MIT 见 design/LICENSE。
func designGrid(props map[string]any) (*figcodec.GridLayout, error) {
	grid, err := designBool(props, "grid")
	if err != nil {
		return nil, err
	}
	if grid == nil || !*grid {
		if props["columns"] != nil || props["rows"] != nil {
			return nil, errors.New("Design JSX columns and rows require grid.")
		}
		return nil, nil
	}
	for _, key := range [...]string{"flex", "wrap", "items", "justify", "flow", "dir"} {
		if props[key] != nil {
			return nil, fmt.Errorf("Design JSX grid does not support %q.", key)
		}
	}
	if props["w"] == "hug" {
		return nil, errors.New("Design JSX grid requires a fixed or parent-assigned container size.")
	}
	layout := &figcodec.GridLayout{HugHeight: props["h"] == "hug" || props["h"] == nil && props["rows"] == nil}
	if layout.Columns, err = designGridTracks(props["columns"]); err != nil {
		return nil, fmt.Errorf("Design JSX grid columns: %w", err)
	}
	if layout.Rows, err = designGridTracks(props["rows"]); err != nil {
		return nil, fmt.Errorf("Design JSX grid rows: %w", err)
	}
	if layout.HugHeight && slices.ContainsFunc(layout.Rows, func(track figcodec.GridTrack) bool {
		return track.Sizing == "FLEX"
	}) {
		return nil, errors.New("Design JSX grid hug height does not support fractional rows.")
	}
	if err := readPadding(props, &layout.Padding); err != nil {
		return nil, err
	}
	gap, shared, err := optionalNumber(props, "gap")
	if err != nil {
		return nil, err
	}
	if shared {
		layout.ColumnGap, layout.RowGap = gap, gap
	} else {
		if layout.ColumnGap, _, err = optionalNumber(props, "columnGap"); err != nil {
			return nil, err
		}
		if layout.RowGap, _, err = optionalNumber(props, "rowGap"); err != nil {
			return nil, err
		}
	}
	return layout, nil
}

func designGridCell(props map[string]any) (figcodec.GridCell, bool, error) {
	var cell figcodec.GridCell
	hasCell := false
	for _, prop := range [...]struct {
		name  string
		dest  *int
		start bool
	}{
		{name: "colStart", dest: &cell.Column, start: true},
		{name: "rowStart", dest: &cell.Row, start: true},
		{name: "colSpan", dest: &cell.ColumnSpan},
		{name: "rowSpan", dest: &cell.RowSpan},
	} {
		raw := props[prop.name]
		for _, alias := range designPropAliases[prop.name] {
			if raw == nil {
				raw = props[alias]
			}
		}
		if raw == nil {
			continue
		}
		minimum := 1.0
		if prop.start {
			minimum = 0
		}
		value, ok := raw.(float64)
		if !ok || !(value >= minimum && value <= figcodec.GridTrackLimit) || math.Trunc(value) != value {
			return cell, false, fmt.Errorf("Design JSX grid %s requires a track index or span in range.", prop.name)
		}
		*prop.dest = int(value)
		hasCell = true
	}
	// TS 仅在提供至少一个起点属性时读取跨度。
	if !hasDesignGridStart(props) {
		cell = figcodec.GridCell{}
	}
	return cell, hasCell, nil
}

func designGridChild(layout *figcodec.LayerLayout, parent figcodec.Node, props map[string]any) error {
	cell, hasCell, err := designGridCell(props)
	if err != nil {
		return err
	}
	if parent.Stack.Direction != "GRID" {
		if hasCell {
			return errors.New("Design JSX grid placement requires a grid parent.")
		}
		return nil
	}
	layout.Absolute = layout.Absolute || props["x"] != nil || props["y"] != nil
	if layout.Absolute {
		if hasCell {
			return errors.New("Design JSX grid placement requires a child in layout flow.")
		}
		return nil
	}
	layout.GridCell = &cell
	layout.Align = ""
	if props["w"] != "fill" && props["grow"] == nil {
		layout.Grow = 0
	}
	if props["h"] == "fill" {
		layout.Align = "STRETCH"
	}
	return nil
}

func hasDesignGridStart(props map[string]any) bool {
	return props["colStart"] != nil || props["col"] != nil || props["rowStart"] != nil || props["row"] != nil
}

func materializeDesignGrid(
	ctx context.Context,
	layout *figcodec.GridLayout,
	children []designElement,
) ([]designElement, error) {
	type placement struct {
		cell              figcodec.GridCell
		anchored, visible bool
	}
	placements := make([]placement, len(children))
	var leadingColumn, leadingRow bool
	for i, child := range children {
		props := child.props
		position, _ := props["position"].(string)
		hasPosition := props["x"] != nil || props["y"] != nil || props["top"] != nil || props["left"] != nil
		if strings.EqualFold(position, "absolute") || hasPosition {
			continue
		}
		cell, _, err := designGridCell(props)
		if err != nil {
			return nil, err
		}
		anchored, visible := hasDesignGridStart(props), props["visible"] != false
		placements[i] = placement{cell: cell, anchored: anchored, visible: visible}
		if anchored && visible {
			leadingColumn = leadingColumn || cell.Column == 0
			leadingRow = leadingRow || cell.Row == 0
		}
	}
	// 正式 TS worker 将部分锚点的缺省 0 传给 Yoga，形成模板前的一条内容轨道。
	// 将该轨道和对应锚点显式保存后，重开仍可按原生轨道重新布局。
	if leadingColumn {
		layout.Columns = append([]figcodec.GridTrack{{Sizing: "HUG"}}, layout.Columns...)
	}
	if leadingRow {
		layout.Rows = append([]figcodec.GridTrack{{Sizing: "HUG"}}, layout.Rows...)
	}
	if leadingColumn || leadingRow {
		children = slices.Clone(children)
	}
	cells := make([]figcodec.GridCell, 0, len(children))
	for i, placement := range placements {
		cell := placement.cell
		if placement.anchored && (leadingColumn || leadingRow) {
			props := maps.Clone(children[i].props)
			if leadingColumn {
				cell.Column++
				props["colStart"] = float64(cell.Column)
			}
			if leadingRow {
				cell.Row++
				props["rowStart"] = float64(cell.Row)
			}
			children[i].props = props
		}
		if placement.visible {
			cells = append(cells, cell)
		}
	}
	return children, layout.MaterializeTracks(ctx, cells)
}

func designGridTracks(raw any) ([]figcodec.GridTrack, error) {
	if raw == nil {
		return nil, nil
	}
	if count, ok := raw.(float64); ok {
		if !(count >= 1 && count <= figcodec.GridTrackLimit) || math.Trunc(count) != count {
			return nil, errors.New("track count must be a positive integer in range")
		}
		tracks := make([]figcodec.GridTrack, int(count))
		for i := range tracks {
			tracks[i] = figcodec.GridTrack{Sizing: "FLEX", Value: 1, IntrinsicMin: true}
		}
		return tracks, nil
	}
	if value, ok := raw.(string); ok {
		return parseDesignGridTrackList(strings.ToLower(value), 0)
	}
	return nil, errors.New("an explicit track count or track list is required")
}

func parseDesignGridTrackList(value string, depth int) ([]figcodec.GridTrack, error) {
	if depth > 8 {
		return nil, errors.New("track functions are nested too deeply")
	}
	var tracks []figcodec.GridTrack
	value = strings.TrimSpace(value)
	for value != "" {
		end, nesting := len(value), 0
		for i, r := range value {
			if unicode.IsSpace(r) && nesting == 0 {
				end = i
				break
			}
			switch r {
			case '(':
				nesting++
			case ')':
				nesting--
			}
			if nesting < 0 {
				break
			}
		}
		token := value[:end]
		if nesting != 0 {
			return nil, fmt.Errorf("invalid grid track %q", token)
		}
		parsed, count, err := parseDesignGridTrack(token, depth)
		if err != nil {
			return nil, err
		}
		if len(parsed)*count > figcodec.GridTrackLimit-len(tracks) {
			return nil, errors.New("track list exceeds the track limit")
		}
		for range count {
			tracks = append(tracks, parsed...)
		}
		value = strings.TrimSpace(value[end:])
	}
	if len(tracks) == 0 {
		return nil, errors.New("track list must not be empty")
	}
	return tracks, nil
}

func parseDesignGridTrack(token string, depth int) ([]figcodec.GridTrack, int, error) {
	if name, args, function := strings.Cut(token, "("); function {
		first, second, comma := strings.Cut(strings.TrimSuffix(args, ")"), ",")
		if comma && strings.HasSuffix(args, ")") {
			switch name {
			case "repeat":
				count, err := strconv.Atoi(strings.TrimSpace(first))
				if err == nil && count > 0 && count <= 100 {
					tracks, err := parseDesignGridTrackList(second, depth+1)
					return tracks, count, err
				}
			case "minmax":
				minimum, err := designCSSLength(first)
				if strings.TrimSpace(first) == "auto" || err == nil && minimum >= 0 {
					// TS 以最大值计算 minmax；导出使用生效的单条轨道。
					tracks, err := parseDesignGridTrackList(second, depth+1)
					if err == nil && len(tracks) == 1 {
						return tracks, 1, nil
					}
				}
			}
		}
		return nil, 0, fmt.Errorf("unsupported grid track function %q", token)
	}
	if token == "auto" {
		return []figcodec.GridTrack{{Sizing: "HUG"}}, 1, nil
	}
	if fraction, ok := strings.CutSuffix(token, "fr"); ok {
		size, err := strconv.ParseFloat(fraction, 32)
		if err == nil && size > 0 && size <= math.MaxFloat32 {
			return []figcodec.GridTrack{{Sizing: "FLEX", Value: float32(size), IntrinsicMin: true}}, 1, nil
		}
	} else {
		size, err := designCSSLength(token)
		if err == nil && size >= 0 && size <= math.MaxFloat32 {
			return []figcodec.GridTrack{{Sizing: "FIXED", Value: float32(size)}}, 1, nil
		}
	}
	return nil, 0, fmt.Errorf("unsupported grid track %q", token)
}
