package prepare

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"

	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
)

func (p *sceneProjection) checkPlacedDrawing(ctx context.Context, root figcodec.ID, reason string) error {
	if p.checkDrawing == nil {
		p.nativeBlock = reason
		return nil
	}
	checked, placed := p.checkedDrawings[root]
	if !placed {
		// 主组件中的实例可在实际放置处收到另一份文字和字形。校验外层放置后的有效内容。
		return nil
	}
	if checked {
		return nil
	}
	if err := p.checkDrawing(ctx, root); err != nil {
		var pathErr *fs.PathError
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.As(err, &pathErr) || errors.Is(err, kiwi.ErrLimit) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
			return err
		}
		return fmt.Errorf("%w: 实例 %s 的%s: %w", ErrUnsupported, root, reason, err)
	}
	p.checkedDrawings[root] = true
	return nil
}

func (p *sceneProjection) findPlacedDrawingRoots(ctx context.Context, roots []figcodec.ID) error {
	pending := slices.Clone(roots)
	seen := make(map[figcodec.ID]bool)
	for len(pending) != 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		id := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if seen[id] {
			continue
		}
		seen[id] = true
		node, ok := p.document.Node(id)
		if !ok {
			continue
		}
		if node.Kind == "INSTANCE" {
			p.checkedDrawings[id] = false
			continue
		}
		pending = append(pending, node.Children...)
	}
	return nil
}
