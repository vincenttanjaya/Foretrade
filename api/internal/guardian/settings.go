package guardian

import (
	"context"
	"encoding/json"
	"errors"
	"math"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
)

// Settings is which checks run and when each speaks.
type Settings struct {
	Liquidation struct {
		On    bool   `json:"on"`
		Steps []Step `json:"steps"` // three, the widest first
	} `json:"liquidation"`
	NoStop struct {
		On      bool    `json:"on"`
		Minutes float64 `json:"minutes"` // how long a position may stand without one first
	} `json:"noStop"`
	StopBeyond struct {
		On bool `json:"on"`
	} `json:"stopBeyond"`
	Break struct {
		On    bool    `json:"on"`
		Hours float64 `json:"hours"` // before the exchange closes for a weekend or a holiday
	} `json:"break"`
	Results struct {
		On   bool    `json:"on"`
		Days float64 `json:"days"` // before a company reports
	} `json:"results"`
	Funding struct {
		On        bool    `json:"on"`
		MarginPct float64 `json:"marginPct"` // paid so far, of the margin; said again at twice and four times that
		DayPct    float64 `json:"dayPct"`    // what a day costs at the current rate, of the margin
	} `json:"funding"`
	Blind struct {
		On bool `json:"on"`
	} `json:"blind"`
}

// Step is one distance to the liquidation: reached at Pct percent, or at Days
// of the stock's own normal days, whichever is wider. Days 0: percent only.
type Step struct {
	Pct  float64 `json:"pct"`
	Days float64 `json:"days"`
}

const steps = 3

// Defaults are the settings of a user who changed nothing. A new 20x position
// on PopDEX stands about 2% from its liquidation: inside the second step.
func Defaults() Settings {
	var s Settings
	s.Liquidation.On, s.Liquidation.Steps = true, []Step{{5, 3}, {3, 1.5}, {1, 0.5}}
	s.NoStop.On, s.NoStop.Minutes = true, 10
	s.StopBeyond.On = true
	s.Break.On, s.Break.Hours = true, 12 // quiet hours can hold a message for a night: earlier than that is still in time
	s.Results.On, s.Results.Days = true, 3
	s.Funding.On, s.Funding.MarginPct, s.Funding.DayPct = true, 10, 2
	s.Blind.On = true
	return s
}

func (s Settings) check() error {
	bad := func(msg string) error { return &app.BadRequest{Msg: msg} }
	in := func(x, lo, hi float64) bool { return !math.IsNaN(x) && x >= lo && x <= hi }
	if len(s.Liquidation.Steps) != steps {
		return bad("Three distances to the liquidation are needed.")
	}
	for i, x := range s.Liquidation.Steps {
		if !in(x.Pct, 0.2, 50) {
			return bad("Each distance to the liquidation must be from 0.2% to 50%.")
		}
		if !in(x.Days, 0, 10) {
			return bad("Normal days must be from 0 to 10.")
		}
		if i > 0 && (x.Pct >= s.Liquidation.Steps[i-1].Pct || x.Days > s.Liquidation.Steps[i-1].Days) {
			return bad("Each warning must be closer to the liquidation than the one before it.")
		}
	}
	switch {
	case !in(s.NoStop.Minutes, 1, 1440):
		return bad("The time without a stop must be from 1 to 1,440 minutes.")
	case !in(s.Break.Hours, 1, 72):
		return bad("The hours before a weekend must be from 1 to 72.")
	case !in(s.Results.Days, 1, 14):
		return bad("The days before results must be from 1 to 14.")
	case !in(s.Funding.MarginPct, 1, 500):
		return bad("The funding paid must be from 1% to 500% of the margin.")
	case !in(s.Funding.DayPct, 0.1, 100):
		return bad("The daily funding must be from 0.1% to 100% of the margin.")
	}
	return nil
}

// Settings is userID's, or the defaults.
func (s *Service) Settings(ctx context.Context, userID string) (Settings, error) {
	out := Defaults()
	var raw []byte
	err := s.d.DB.QueryRow(ctx, "select settings from guardian_settings where user_id = $1", userID).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, nil
	}
	if err == nil {
		err = json.Unmarshal(raw, &out) // a check added since then keeps its default
	}
	return out, err
}

func (s *Service) save(ctx context.Context, userID string, in Settings) error {
	if err := in.check(); err != nil {
		return err
	}
	raw, err := json.Marshal(in)
	if err != nil {
		return err
	}
	_, err = s.d.DB.Exec(ctx, `insert into guardian_settings (user_id, settings) values ($1, $2)
		on conflict (user_id) do update set settings = excluded.settings, updated_at = now()`, userID, raw)
	return err
}
