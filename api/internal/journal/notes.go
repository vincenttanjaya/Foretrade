package journal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
)

// Note is what the user wrote about one round trip, before or after its close.
type Note struct {
	Setup        string    `json:"setup"` // why: one of the user's own tags, or ""
	PlanStop     *float64  `json:"planStop"`
	PlanTarget   *float64  `json:"planTarget"`
	PlanStopLate bool      `json:"planStopLate"` // the planned stop was written after the close, so it sets no R
	Invalidation string    `json:"invalidation"` // what would prove me wrong
	Feeling      string    `json:"feeling"`      // one of Feelings, or ""
	Mistakes     []string  `json:"mistakes"`     // of Mistakes
	Rating       string    `json:"rating"`       // of the decision, not the result: good | ok | poor | ""
	Text         string    `json:"text"`
	Skipped      bool      `json:"skipped"` // the user waved the prompt after the close away
	UpdatedAt    time.Time `json:"updatedAt"`

	planStopAt *time.Time
}

// The plain choices of a note.
var (
	Feelings = []string{"calm", "confident", "nervous", "fomo", "frustrated"}
	Mistakes = []string{"no_plan", "chased", "too_big", "no_stop", "moved_stop", "early_exit", "late_exit", "revenge"}
	Ratings  = []string{"good", "ok", "poor"}
)

// defaultSetups are the tags a user starts with; the list is theirs to change.
var defaultSetups = []string{"Good business, cheap price", "Pullback in an uptrend", "Breakout", "Range bounce", "News or earnings", "Fading a spike"}

const (
	maxSetups       = 20
	maxSetupLen     = 40 // runes
	maxInvalidation = 500
	maxNoteText     = 4000
)

// Settings are the user's own setup tags and whether the app asks for a note after a close.
type Settings struct {
	Setups []string `json:"setups"`
	Prompt bool     `json:"prompt"`
}

func readNotes(ctx context.Context, db *pgxpool.Pool, userID string) (map[string]*Note, error) {
	rows, err := db.Query(ctx, `select trade_id, setup, plan_stop, plan_target, plan_stop_at, invalidation, feeling, mistakes, rating, text, skipped, updated_at
		from journal_notes where user_id = $1`, userID)
	if err != nil {
		return nil, err
	}
	out := map[string]*Note{}
	_, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (struct{}, error) {
		var id string
		n := &Note{}
		err := r.Scan(&id, &n.Setup, &n.PlanStop, &n.PlanTarget, &n.planStopAt, &n.Invalidation, &n.Feeling, &n.Mistakes, &n.Rating, &n.Text, &n.Skipped, &n.UpdatedAt)
		out[id] = n
		return struct{}{}, err
	})
	return out, err
}

// field is one optional JSON field of a PATCH: absent leaves the stored value alone.
type field[T any] struct {
	set bool
	v   T
}

func (f *field[T]) UnmarshalJSON(b []byte) error {
	f.set = true
	return json.Unmarshal(b, &f.v)
}

// notePatch is the body of PATCH …/note.
type notePatch struct {
	Setup        field[string]   `json:"setup"`
	PlanStop     field[*float64] `json:"planStop"`
	PlanTarget   field[*float64] `json:"planTarget"`
	Invalidation field[string]   `json:"invalidation"`
	Feeling      field[string]   `json:"feeling"`
	Mistakes     field[[]string] `json:"mistakes"`
	Rating       field[string]   `json:"rating"`
	Text         field[string]   `json:"text"`
	Skipped      field[bool]     `json:"skipped"`
}

func (p *notePatch) validate() error {
	bad := func(format string, a ...any) error { return &app.BadRequest{Msg: fmt.Sprintf(format, a...)} }
	p.Setup.v, p.Invalidation.v, p.Text.v = strings.TrimSpace(p.Setup.v), strings.TrimSpace(p.Invalidation.v), strings.TrimSpace(p.Text.v)
	price := func(v *float64) bool { return v == nil || *v > 0 && !math.IsInf(*v, 0) }
	switch {
	case utf8.RuneCountInString(p.Setup.v) > maxSetupLen:
		return bad("A setup tag can have at most %d characters.", maxSetupLen)
	case strings.EqualFold(p.Setup.v, NoSetup):
		return bad(`"None" is what trades without a tag are filed under. Pick another name.`)
	case !price(p.PlanStop.v), !price(p.PlanTarget.v):
		return bad("planStop and planTarget must be positive prices.")
	case utf8.RuneCountInString(p.Invalidation.v) > maxInvalidation:
		return bad("What would prove you wrong can have at most %d characters.", maxInvalidation)
	case utf8.RuneCountInString(p.Text.v) > maxNoteText:
		return bad("A note can have at most %d characters.", maxNoteText)
	case p.Feeling.v != "" && !slices.Contains(Feelings, p.Feeling.v):
		return bad("feeling must be one of %s, or empty.", strings.Join(Feelings, ", "))
	case p.Rating.v != "" && !slices.Contains(Ratings, p.Rating.v):
		return bad("rating must be good, ok, poor or empty.")
	}
	for _, m := range p.Mistakes.v {
		if !slices.Contains(Mistakes, m) {
			return bad("mistakes must be of %s.", strings.Join(Mistakes, ", "))
		}
	}
	slices.Sort(p.Mistakes.v)
	p.Mistakes.v = slices.Compact(p.Mistakes.v)
	return nil
}

// annotate changes the fields p names of the note on one of the user's own trades, in one statement: two devices that
// write different fields at once both land.
func (s *Service) annotate(ctx context.Context, userID string, t *Trade, p notePatch) error {
	if err := p.validate(); err != nil {
		return err
	}
	if t.Note != nil && t.noteID != t.ID { // it was written while the trade had another name
		if _, err := s.d.DB.Exec(ctx, `update journal_notes n set trade_id = $3 where user_id = $1 and trade_id = $2
			and not exists (select from journal_notes where user_id = $1 and trade_id = $3)`, userID, t.noteID, t.ID); err != nil {
			return err
		}
	}
	mistakes := p.Mistakes.v
	if mistakes == nil {
		mistakes = []string{}
	}
	_, err := s.d.DB.Exec(ctx, `
		insert into journal_notes as n (user_id, trade_id, setup, plan_stop, plan_stop_at, plan_target, invalidation, feeling, mistakes, rating, text, skipped)
		values ($1, $2, $3, $5, case when $5::float8 is not null then clock_timestamp() end, $7, $9, $11, $13, $15, $17, $19)
		on conflict (user_id, trade_id) do update set
			setup = case when $4 then excluded.setup else n.setup end,
			plan_stop_at = case when $6 and excluded.plan_stop is distinct from n.plan_stop then excluded.plan_stop_at else n.plan_stop_at end,
			plan_stop = case when $6 then excluded.plan_stop else n.plan_stop end,
			plan_target = case when $8 then excluded.plan_target else n.plan_target end,
			invalidation = case when $10 then excluded.invalidation else n.invalidation end,
			feeling = case when $12 then excluded.feeling else n.feeling end,
			mistakes = case when $14 then excluded.mistakes else n.mistakes end,
			rating = case when $16 then excluded.rating else n.rating end,
			text = case when $18 then excluded.text else n.text end,
			skipped = case when $20 then excluded.skipped else n.skipped end,
			updated_at = clock_timestamp()`,
		userID, t.ID, p.Setup.v, p.Setup.set, p.PlanStop.v, p.PlanStop.set, p.PlanTarget.v, p.PlanTarget.set, p.Invalidation.v, p.Invalidation.set,
		p.Feeling.v, p.Feeling.set, mistakes, p.Mistakes.set, p.Rating.v, p.Rating.set, p.Text.v, p.Text.set, p.Skipped.v, p.Skipped.set)
	return err
}

func (s *Service) settings(ctx context.Context, userID string) (Settings, error) {
	out := Settings{Prompt: true}
	err := s.d.DB.QueryRow(ctx, "select setups, prompt from journal_settings where user_id = $1", userID).Scan(&out.Setups, &out.Prompt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Settings{Setups: slices.Clone(defaultSetups), Prompt: true}, nil
	}
	return out, err
}

func (s *Service) saveSettings(ctx context.Context, userID string, in Settings) (Settings, error) {
	setups := []string{}
	for _, tag := range in.Setups {
		tag = strings.Join(strings.Fields(tag), " ")
		switch {
		case tag == "" || slices.ContainsFunc(setups, func(have string) bool { return strings.EqualFold(have, tag) }):
			continue
		case utf8.RuneCountInString(tag) > maxSetupLen:
			return in, &app.BadRequest{Msg: fmt.Sprintf("A setup tag can have at most %d characters.", maxSetupLen)}
		case strings.EqualFold(tag, NoSetup):
			return in, &app.BadRequest{Msg: `"None" is what trades without a tag are filed under. Pick another name.`}
		}
		setups = append(setups, tag)
	}
	if len(setups) > maxSetups {
		return in, &app.BadRequest{Msg: fmt.Sprintf("You can keep at most %d setup tags.", maxSetups)}
	}
	in.Setups = setups
	_, err := s.d.DB.Exec(ctx, `insert into journal_settings (user_id, setups, prompt) values ($1, $2, $3)
		on conflict (user_id) do update set setups = excluded.setups, prompt = excluded.prompt`, userID, in.Setups, in.Prompt)
	return in, err
}

// promptWindow: a close older than this is not asked about any more.
const promptWindow = 24 * time.Hour

// toAsk is the trade to ask three quick questions about: the user's newest close by hand, from the last day, that has
// neither been answered nor waved away. nil otherwise: older ones are never chased.
func (s *Service) toAsk(ctx context.Context, userID string, now time.Time) (*Trade, error) {
	var newest *Trade
	for _, account := range []string{Paper, Real} {
		h, err := s.load(ctx, userID, account)
		if err != nil {
			if account == Real && ctx.Err() == nil { // it must not hold up the question about a paper trade
				slog.Warn("journal: real account for the question after a close", "err", err)
				continue
			}
			return nil, err
		}
		for _, t := range h.pick(Filter{Status: "closed", SinceReset: true}) {
			if byHand(&t) {
				if newest == nil || t.ClosedAt.After(*newest.ClosedAt) {
					newest = &t
				}
				break
			}
		}
	}
	if newest == nil || now.Sub(*newest.ClosedAt) > promptWindow {
		return nil, nil
	}
	if n := newest.Note; n != nil && (n.Skipped || n.Rating != "" || n.Feeling != "") {
		return nil, nil
	}
	return newest, nil
}

// CheckNote says what PATCH …/note would refuse about a body, for one that is only proposed yet.
func CheckNote(body []byte) error {
	var p notePatch
	if err := json.Unmarshal(body, &p); err != nil {
		return &app.BadRequest{Msg: "That is not a note."}
	}
	return p.validate()
}
