package today

import (
	"context"
	"strings"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/reasons"
)

// reasons is the saved reasons that broke or whose review date came, until the
// user has looked at them.
func (s *Service) reasons(ctx context.Context, userID string, _ time.Time) (Found, error) {
	list, open, err := reasons.New(s.d).Waiting(ctx, userID)
	if err != nil || open == 0 {
		return Found{}, err
	}
	out := Found{Checked: count(open, "saved reason")}
	for _, w := range list {
		out.Items = append(out.Items, reasonItem(w))
	}
	return out, nil
}

func reasonItem(w reasons.Waiting) Item {
	i := Item{Key: "reason:" + w.ID, Kind: "reason_due", Level: Info, Symbol: w.Symbol, Rank: 25, At: &w.At,
		Text: "Time to look at your reason for " + w.Symbol + " again.", Action: &Action{"Look at it", "/ideas/reasons/" + w.ID}}
	if len(w.Broken) > 0 {
		i.Kind, i.Level = "reason_broken", Careful
		i.Text = "What you said would prove you wrong about " + w.Symbol + " has happened."
		i.Detail = clip(strings.Join(w.Broken, "; ")+".", 200)
	}
	return i
}
