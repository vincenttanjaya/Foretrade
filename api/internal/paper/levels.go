package paper

import "context"

// SetLevels moves the stop and target of userID's position on symbol, each only when set (LevelAt), as a PATCH of the
// position does: targets on the way, the break-even move and a trailing stop stay as they are.
func (e *Engine) SetLevels(ctx context.Context, userID, symbol string, stop, target Level) (Portfolio, error) {
	return e.protect(ctx, userID, symbol, stop, target, nil)
}
