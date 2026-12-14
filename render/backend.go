package render

import "context"

// PNGBackend renders a projected frame to PNG. Implementations must report
// unsupported operations instead of returning an incomplete image. Backends
// can differ in supported drawing semantics, sampling and font shaping.
type PNGBackend interface {
	PNG(context.Context, Frame) ([]byte, error)
}

// Validate checks drawing parameters, nesting and resource budgets without
// executing the backend. Backends must additionally check their own features.
func (f Frame) Validate(ctx context.Context) error { return f.validate(ctx) }
