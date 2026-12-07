package preview

import (
	"context"
	"slices"

	figcodec "github.com/godeps/gofig/codec"
)

func (b *frameBuilder) resolvePaintVariables(ctx context.Context, id figcodec.ID, paints []figcodec.Paint, scope *figcodec.VariableScope) error {
	if !slices.ContainsFunc(paints, func(paint figcodec.Paint) bool { return paint.Bound && paint.Visible }) {
		return nil
	}
	if scope == nil {
		resolver, err := b.styles.Variables(ctx, nil)
		if err != nil {
			return err
		}
		scope, err = resolver.Scope(ctx, id)
		if err != nil {
			return err
		}
	}
	for i, paint := range paints {
		if paint.Bound && paint.Visible {
			resolved, _, err := scope.ResolvePaintColor(paint)
			if err != nil {
				return err
			}
			paints[i] = resolved
		}
	}
	return nil
}
