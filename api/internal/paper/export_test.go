package paper

import "context"

// CheckStops is one look of the watcher, for the tests outside this package.
func (e *Engine) CheckStops(ctx context.Context) error { return e.checkStops(ctx) }
