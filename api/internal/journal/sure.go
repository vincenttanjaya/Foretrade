package journal

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/forecast"
	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

// "How sure are you?": the chance the user gave a trade of working, and what came of it. A trade works when it closes
// with a profit after fees and funding: the win every other figure here counts. "Target before stop" is not the
// measure: many trades have no target, levels move, and a trade closed by hand would have no answer.

// Sure is what the user said.
type Sure struct {
	Pct int       `json:"pct"` // one of paper.SureLevels
	At  time.Time `json:"at"`
}

const (
	surePaper = 5 * time.Minute // after the opening fill: long enough to mend a slip, too short to see how it goes
	sureReal  = time.Hour       // a real order is placed elsewhere, so there is no ticket to ask on
	sureMost  = 20              // answers on one trade, changes included
	sureNear  = 15              // points: a range this close to what was said on both sides says the two agree
)

// said is one stored answer; a nil pct took the one before back.
type said struct {
	pct *int
	at  time.Time
}

func readSure(ctx context.Context, db *pgxpool.Pool, userID string) (map[string][]said, error) {
	rows, err := db.Query(ctx, "select trade_id, pct, at from trade_sure where user_id = $1 order by id", userID)
	if err != nil {
		return nil, err
	}
	out := map[string][]said{}
	var id string
	var x said
	_, err = pgx.ForEachRow(rows, []any{&id, &x.pct, &x.at}, func() error {
		out[id] = append(out[id], x)
		x.pct = nil
		return nil
	})
	return out, err
}

// setSure puts the answer in force on t: the last one given before the trade closed. What was said after that is
// hindsight, also when the exchange's close was read only later. SureUntil is when an open trade's answer is final.
func (t *Trade) setSure(all map[string][]said, now time.Time) {
	list := slices.Clone(all[t.ID])
	if len(all) > 0 {
		for _, id := range t.formerIDs() {
			list = append(list, all[id]...)
		}
	}
	slices.SortStableFunc(list, func(a, b said) int { return a.at.Compare(b.at) })
	for _, x := range list {
		if t.ClosedAt != nil && x.at.After(*t.ClosedAt) {
			break
		}
		t.Sure = nil
		if x.pct != nil {
			t.Sure = &Sure{Pct: *x.pct, At: x.at}
		}
	}
	if t.Status != "open" || t.Partial { // of a partial one nobody knows when it began
		return
	}
	window := surePaper
	if t.Account == Real {
		window = sureReal
	}
	if until := t.OpenedAt.Add(window); now.Before(until) {
		t.SureUntil = &until
	}
}

// saySure stores what the user says about one of their own trades now; nil takes it back.
func (s *Service) saySure(ctx context.Context, userID string, t *Trade, pct *int) error {
	if err := paper.CheckSure(pct); err != nil {
		return badRequest(err.Error())
	}
	if t.SureUntil == nil {
		if t.Account == Real {
			return &app.Conflict{Msg: "This can only be answered in the first hour after a trade opens, while it is open."}
		}
		return &app.Conflict{Msg: "This can only be changed in the first 5 minutes after a trade opens, while it is open."}
	}
	return pgx.BeginFunc(ctx, s.d.DB, func(tx pgx.Tx) error {
		// A paper fill takes this lock, so the trade can't close between the check and the answer.
		if _, err := tx.Exec(ctx, "select 1 from accounts where user_id = $1 for update", userID); err != nil {
			return err
		}
		if t.Account == Paper {
			var same bool
			if err := tx.QueryRow(ctx, `select exists (select from trades where user_id = $1 and 'p_' || id = $2)
				and not exists (select from trades where user_id = $1 and symbol = $3 and created_at > $4)`,
				userID, t.ID, t.Symbol, t.fills[len(t.fills)-1].At).Scan(&same); err != nil {
				return err
			}
			if !same {
				return &app.Conflict{Msg: "This trade changed just now. Look at it again."}
			}
		}
		tag, err := tx.Exec(ctx, `insert into trade_sure (user_id, trade_id, pct) select $1, $2, $3
			where clock_timestamp() < $4 and (select count(*) from trade_sure where user_id = $1 and trade_id = $2) < $5`,
			userID, t.ID, pct, *t.SureUntil, sureMost)
		if err == nil && tag.RowsAffected() == 0 {
			return &app.Conflict{Msg: "Your answer is final now: the time to change it is over, or it was changed too often."}
		}
		return err
	})
}

func (s *Service) handleSure(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Pct json.RawMessage `json:"pct"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return badRequest(err.Error())
	}
	var pct *int
	if in.Pct == nil || json.Unmarshal(in.Pct, &pct) != nil {
		return badRequest("Send pct: 30, 40, 50, 60, 70, 80 or 90, or null to take it back.")
	}
	t, err := s.owned(r)
	if err != nil {
		return err
	}
	if err := s.saySure(r.Context(), httpx.UserID(r.Context()), t, pct); err != nil {
		return err
	}
	if t, err = s.owned(r); err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"trade": t})
	return nil
}

// Calibration holds what the user said against what happened, over closed trades with an answer. All, Levels and Score
// stay empty until there are Need of them.
type Calibration struct {
	Trades       int        `json:"trades"`       // closed, with an answer
	Need         int        `json:"need"`         // MinTrades
	Open         int        `json:"open"`         // answered and not closed yet: they count nowhere
	NoResult     int        `json:"noResult"`     // answered, but cut off by a reset, or with fills missing
	CostsMissing int        `json:"costsMissing"` // of Trades, real ones: some fees or the funding are not known, so a small win can be a loss
	Headline     string     `json:"headline"`     // the level that says most, in one sentence; "" until then, like Detail
	Detail       string     `json:"detail"`       // what the sample supports about it
	All          *SureRow   `json:"all"`          // every answer together; Said is their average
	Levels       []SureRow  `json:"levels"`       // from the highest
	Score        *SureScore `json:"score"`
}

// SureRow is what came of the trades the user gave one chance.
type SureRow struct {
	Said   float64 `json:"said"` // percent
	Trades int     `json:"trades"`
	Worked int     `json:"worked"`
	Rate   Range   `json:"rate"` // percent that worked, Wilson 95%
	// Verdict is early (fewer than 10 trades), over (it worked less often than said, by more than chance leaves room
	// for), under (more often), fits (the whole range is within 15 points of what was said) or unclear (too wide to say).
	Verdict string `json:"verdict"`
}

// SureScore is the Brier score of the answers, lower is better, beside that of saying the user's own average every time.
type SureScore struct {
	Brier      float64 `json:"brier"`
	Average    float64 `json:"average"`
	AveragePct float64 `json:"averagePct"` // the share of these trades that worked
	Verdict    string  `json:"verdict"`    // the forecasts' own claim: too_few | ahead | no_edge | behind
	Need       int     `json:"need"`       // trades it takes to say which is better
}

func sureRow(pct float64, worked, n int) SureRow {
	r := SureRow{Said: pct, Trades: n, Worked: worked, Rate: winRate(worked, n), Verdict: "unclear"}
	low, high := *r.Rate.Low, *r.Rate.High
	switch {
	case n < minSide:
		r.Verdict = "early"
	case high < pct:
		r.Verdict = "over"
	case low > pct:
		r.Verdict = "under"
	case low >= pct-sureNear && high <= pct+sureNear:
		r.Verdict = "fits"
	}
	return r
}

// calibrate reads trades of one account kind; it is pure.
func calibrate(trades []Trade) Calibration {
	c := Calibration{Need: MinTrades, Levels: []SureRow{}}
	var p []float64
	var happened []bool
	n, won := map[int]int{}, map[int]int{}
	worked, sum := 0, 0
	for i := range trades {
		t := &trades[i]
		if t.Sure == nil {
			continue
		}
		switch t.Status {
		case "open":
			c.Open++
			continue
		case "closed":
		default:
			c.NoResult++
			continue
		}
		c.Trades++
		c.CostsMissing += btoi(t.FeesMissing || t.FundingMissing)
		win := t.Pnl > 0
		p, happened = append(p, float64(t.Sure.Pct)/100), append(happened, win)
		n[t.Sure.Pct]++
		won[t.Sure.Pct] += btoi(win)
		worked += btoi(win)
		sum += t.Sure.Pct
	}
	if c.Trades < MinTrades {
		return c
	}
	c.All = new(sureRow(float64(sum)/float64(c.Trades), worked, c.Trades))
	for _, pct := range slices.Backward(paper.SureLevels) {
		if n[pct] > 0 {
			c.Levels = append(c.Levels, sureRow(float64(pct), won[pct], n[pct]))
		}
	}
	share := float64(worked) / float64(c.Trades)
	tr := forecast.ScoreChances(p, happened, share)
	c.Score = &SureScore{Brier: *tr.Brier, Average: *tr.AnchorBrier, AveragePct: share * 100, Verdict: tr.Claim.Status, Need: tr.Claim.MinN}

	// The level that says most: one that is off by more than chance, else the one used most.
	off := func(r SureRow) int { return btoi(r.Verdict == "over" || r.Verdict == "under") }
	top := slices.MaxFunc(c.Levels, func(a, b SureRow) int { return cmp.Or(off(a)-off(b), a.Trades-b.Trades) })
	c.Headline = fmt.Sprintf("When you said %.0f%%, it worked %.0f%% of the time (%d of %d).", top.Said, top.Rate.Value, top.Worked, top.Trades)
	c.Detail = map[string]string{
		"over":    "That is less often than you said, by more than chance would explain.",
		"under":   "That is more often than you said, by more than chance would explain.",
		"fits":    "That is close to what you said.",
		"early":   fmt.Sprintf("That is too few trades to say anything about: it takes %d at one level.", minSide),
		"unclear": "The range is still too wide to say whether you are off.",
	}[top.Verdict]
	return c
}

// sureText is the answer for the export.
func (t *Trade) sureText() string {
	if t.Sure == nil {
		return ""
	}
	return strconv.Itoa(t.Sure.Pct)
}
