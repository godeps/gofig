package codec

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
)

var createdPaintBindingPattern = regexp.MustCompile(`^(fills|strokes)/([0-9]+)(?:/gradientStops/([0-9]+))?/color$`)

type createdPaintBinding struct {
	list        string
	index, stop int
}

func parseCreatedPaintBinding(path string) (createdPaintBinding, bool) {
	match := createdPaintBindingPattern.FindStringSubmatch(path)
	if match == nil {
		return createdPaintBinding{}, false
	}
	index, _ := strconv.Atoi(match[2])
	stop := -1
	if match[3] != "" {
		stop, _ = strconv.Atoi(match[3])
	}
	return createdPaintBinding{list: match[1], index: index, stop: stop}, true
}

func (scope *VariableScope) prepareCreatedPaintBinding(spec *LayerSpec, path string, target createdPaintBinding, resource VariableResource) error {
	if resource.ValueType != "COLOR" {
		return fmt.Errorf("Cannot bind %s variable to color field %q.", resource.ValueType, path)
	}
	paints := spec.Visual.Fills
	if target.list == "strokes" {
		paints = spec.Visual.Strokes
	}
	if target.index >= len(paints) {
		return fmt.Errorf("Index %d out of range for %s (length %d).", target.index, target.list, len(paints))
	}
	ref := createdVariableRef(resource)
	color, _, err := scope.resolver.index.boundColor(ref, scope.Value)
	if err != nil {
		return fmt.Errorf("Design JSX binding %q: %w", path, err)
	}
	paint := &paints[target.index]
	if target.stop < 0 {
		if paint.Kind != "SOLID" {
			return fmt.Errorf("Whole-paint color binding %q requires a solid paint.", path)
		}
		if path == fmt.Sprintf("%s/%d/color", target.list, target.index) {
			paint.ColorBinding = &ref
		}
		paint.Opacity, color.A = color.A, 1
		paint.Color = color
		return nil
	}
	if paint.Gradient == nil || target.stop >= len(paint.Gradient.Stops) {
		return fmt.Errorf("Gradient stop %d does not exist on %s/%d.", target.stop, target.list, target.index)
	}
	gradient := *paint.Gradient
	gradient.Stops = slices.Clone(gradient.Stops)
	gradient.Stops[target.stop].Color = color
	if path == fmt.Sprintf("%s/%d/gradientStops/%d/color", target.list, target.index, target.stop) {
		gradient.Stops[target.stop].Binding = &ref
	}
	paint.Gradient = &gradient
	return nil
}
