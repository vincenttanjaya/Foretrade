package reasons

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/value"
)

// Choice is one kind of condition as the form offers it for a market.
type Choice struct {
	Kind    string   `json:"kind"`
	Label   string   `json:"label"`   // "Earnings per share fall by more than"
	Unit    string   `json:"unit"`    // %, points, a currency, "date", "" when there is nothing to fill in
	Suggest *float64 `json:"suggest"` // a sensible first value, never a recommendation
	Now     string   `json:"now"`     // the figure it is held against
	Why     string   `json:"why"`     // why it cannot be checked, "" when it can
	Keys    []Named  `json:"keys"`    // Warns: the warnings that are clear today
}

type Named struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

// Choices is what a reason on a market can be saved with right now.
type Choices struct {
	Symbol     string         `json:"symbol"`
	Name       string         `json:"name"`
	Company    bool           `json:"company"`
	Facts      []value.Figure `json:"facts"` // what will be kept
	Conditions []Choice       `json:"conditions"`
	Open       []Brief        `json:"open"` // the user's open reasons on it
}

// Brief points at a reason.
type Brief struct {
	ID    string `json:"id"`
	Side  string `json:"side"`
	Words string `json:"words"`
	State string `json:"state"`
}

func (s *Service) handleChoices(w http.ResponseWriter, r *http.Request) {
	out, err := s.choices(r.Context(), httpx.UserID(r.Context()), r.URL.Query().Get("symbol"), r.URL.Query().Get("side"))
	if err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (s *Service) choices(ctx context.Context, userID, symbol, side string) (Choices, error) {
	sub, err := s.look(ctx, symbol)
	if errors.Is(err, app.ErrNotFound) {
		if _, ok := market.Lookup(symbol); !ok {
			return Choices{}, err
		}
	}
	if err != nil {
		return Choices{}, err
	}
	out := Choices{Symbol: sub.symbol, Name: sub.name, Company: sub.company, Facts: sub.basis.Figures, Conditions: offered(sub, side), Open: []Brief{}}
	p, err := s.List(ctx, userID, Query{Symbol: sub.symbol})
	for _, x := range p.Reasons {
		out.Open = append(out.Open, Brief{x.ID, x.Side, clip(x.Words, 160), x.Check.State})
	}
	return out, err
}

// offered are the conditions the app can measure for this market. One that has
// no figure to be held against today is listed with the reason, not hidden.
func offered(sub subject, side string) []Choice {
	b := sub.basis
	figure := func(key string) (value.Figure, string) {
		f, ok := b.Figure(key)
		switch {
		case !ok:
			return f, "Its accounts do not show this."
		case f.Value == nil:
			return f, f.Why
		}
		return f, ""
	}
	price, _ := figure(value.FigPrice) // a line can be set without a price today
	line := Choice{Kind: PriceBelow, Label: "The price closes below", Unit: b.Currency, Now: price.Text, Keys: []Named{}}
	times := 0.8
	if side == Short {
		line.Kind, line.Label, times = PriceAbove, "The price closes above", 1.2
	}
	if line.Unit == "" {
		line.Why = "There is no price for it yet, so its currency is not known."
	}
	if price.Value != nil {
		line.Suggest = round(*price.Value * times)
	}
	out := []Choice{line}
	if sub.company && side != Short {
		eps, why := figure(value.FigEPS)
		if why == "" && *eps.Value <= 0 {
			why = "It makes a loss, so a fall in percent has no meaning."
		}
		out = append(out, Choice{Kind: EarningsFall, Label: "Earnings per share fall by more than", Unit: "%", Suggest: num(10), Now: eps.Text, Why: why, Keys: []Named{}})
		m, why := figure(value.FigMargin)
		out = append(out, Choice{Kind: MarginFall, Label: "Operating margin falls by more than", Unit: "points", Suggest: num(3), Now: m.Text, Why: why, Keys: []Named{}})
		d, why := figure(value.FigNetDebt)
		debt := Choice{Kind: DebtRise, Label: "Net debt rises by more than", Unit: "%", Suggest: num(25), Now: d.Text, Why: why, Keys: []Named{}}
		if why == "" && *d.Value <= 0 {
			debt.Label, debt.Unit, debt.Suggest = "It owes more than it holds in cash", "", nil
		}
		out = append(out, debt)

		warn := Choice{Kind: Warns, Label: "A warning appears", Keys: []Named{}}
		for _, w := range b.Trap {
			if w.State == "clear" {
				warn.Keys = append(warn.Keys, Named{w.Key, w.Label})
			}
		}
		if len(warn.Keys) == 0 {
			warn.Why = "No warning is measured and clear today."
		}
		worse := Choice{Kind: BusinessWorse, Label: "“Is the business still good?” gets a worse answer", Now: word[b.Business.Verdict], Keys: []Named{}}
		switch rank[b.Business.Verdict] {
		case 0:
			worse.Now, worse.Why = "", "Too few figures to judge the business today."
		case 1:
			worse.Why = "The answer is no already."
		}
		out = append(out, warn, worse)
	}
	return append(out, Choice{Kind: DatePasses, Label: "This day passes", Unit: "date", Keys: []Named{}})
}

func num(v float64) *float64 { return &v }

// round keeps two significant figures, as a person would set a line.
func round(v float64) *float64 {
	if !(v > 0) {
		return nil
	}
	p := math.Pow(10, math.Floor(math.Log10(v))-1)
	if p >= 1 {
		return num(math.Round(v/p) * p)
	}
	q := math.Round(1 / p) // dividing by a whole number keeps 0.12 from becoming 0.12000000000000001
	return num(math.Round(v*q) / q)
}

// limits are the values a condition takes, both included.
var limits = map[string][2]float64{EarningsFall: {1, 95}, MarginFall: {0.5, 50}, DebtRise: {1, 500}}

// conditions checks what the user chose against what can be measured, and
// writes each one's sentence. One that is so already would be broken at birth.
func (s *Service) conditions(in Draft, sub subject) ([]Condition, error) {
	if len(in.Conditions) > maxConditions {
		return nil, bad("Choose at most %d conditions.", maxConditions)
	}
	choices := map[string]Choice{}
	for _, c := range offered(sub, in.Side) {
		choices[c.Kind] = c
	}
	out := []Condition{}
	seen := map[string]bool{}
	for i, x := range in.Conditions {
		c := Condition{ID: "c" + string(rune('1'+i)), Kind: x.Kind}
		ch, ok := choices[x.Kind]
		if !ok {
			return nil, bad("Foretrade cannot check that condition for %s.", sub.name)
		}
		if ch.Why != "" {
			return nil, bad("“%s” cannot be checked: %s", ch.Label, ch.Why)
		}
		if seen[x.Kind+x.Key] {
			return nil, bad("“%s” is there twice.", ch.Label)
		}
		seen[x.Kind+x.Key] = true
		switch x.Kind {
		case PriceBelow, PriceAbove:
			if x.Value == nil || !(*x.Value > 0) || *x.Value > 1e12 {
				return nil, bad("Give the price as a number above zero.")
			}
			c.Value, c.Label = x.Value, ch.Label+" "+value.Say(value.FigPrice, ch.Unit, *x.Value)
		case EarningsFall, MarginFall, DebtRise:
			if ch.Unit == "" { // more cash than debt: any debt breaks it
				c.Value, c.Label = num(0), ch.Label
				break
			}
			lim := limits[x.Kind]
			if x.Value == nil || !(*x.Value >= lim[0]) || *x.Value > lim[1] {
				return nil, bad("“%s” takes a number from %s to %s.", ch.Label, number(lim[0]), number(lim[1]))
			}
			unit := "%"
			if ch.Unit == "points" {
				unit = " points"
				if *x.Value == 1 {
					unit = " point"
				}
			}
			c.Value, c.Label = x.Value, ch.Label+" "+strconv.FormatFloat(*x.Value, 'f', -1, 64)+unit+" from "+ch.Now
		case Warns:
			for _, k := range ch.Keys {
				if k.Key == x.Key {
					c.Key, c.Label = k.Key, "This warning appears: "+k.Label
				}
			}
			if c.Key == "" {
				return nil, bad("Choose a warning that is measured and clear today.")
			}
		case BusinessWorse:
			c.Label = "“Is the business still good?” gets a worse answer than “" + ch.Now + "”"
		case DatePasses:
			if _, err := s.ahead(x.Date, "The day in a condition"); err != nil {
				return nil, err
			}
			c.Date, c.Label = x.Date, longDate(x.Date)+" passes"
		}
		out = append(out, c)
	}
	for _, c := range judge(sub.basis, day(s.now()), in.Side, out, sub.present, s.now()).Conditions {
		if c.State == Broken {
			return nil, bad("“%s” is so already: %s", c.Label, strings.TrimSpace(c.Text))
		}
	}
	return out, nil
}
