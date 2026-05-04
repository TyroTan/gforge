package queue

import "context"

// FuncHandler adapts a plain function to the OpHandler interface.
// Wiring of concrete handlers happens at the composition root (server/queue.go).
type FuncHandler struct {
	fn func(ctx context.Context, item WorkItem) error
}

// HandlerFunc returns an OpHandler backed by fn.
func HandlerFunc(fn func(ctx context.Context, item WorkItem) error) OpHandler {
	return FuncHandler{fn: fn}
}

func (f FuncHandler) Handle(ctx context.Context, item WorkItem) error {
	return f.fn(ctx, item)
}
