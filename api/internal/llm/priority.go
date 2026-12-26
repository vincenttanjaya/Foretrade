package llm

import "context"

// Who a call is for. A context carries it, so the features between a job and
// its model calls need to know nothing of it. Unmarked, someone is waiting.
type priorityKey struct{}

type priority struct{ background, small bool }

// Background marks the calls under ctx as work nobody is waiting for on the
// screen: where calls queue (the codex provider), they let the others go first.
func Background(ctx context.Context) context.Context {
	p := priorityOf(ctx)
	p.background = true
	return context.WithValue(ctx, priorityKey{}, p)
}

// Small is Background for a short routine job (the news brief, a line under a
// signal): it also runs on Settings.SmallModel when one is set. Not for work
// whose result names the model it came from.
func Small(ctx context.Context) context.Context {
	return context.WithValue(ctx, priorityKey{}, priority{background: true, small: true})
}

func priorityOf(ctx context.Context) priority {
	p, _ := ctx.Value(priorityKey{}).(priority)
	return p
}
