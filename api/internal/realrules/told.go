package realrules

import "github.com/vincenttanjaya/Foretrade/api/internal/plan"

// Told is an account against the rules in the few words an agent needs.
type Told struct {
	Name    string   `json:"name"` // the user's own text
	Unread  string   `json:"unread,omitempty"`
	Today   Result   `json:"today"`
	Week    Result   `json:"week"`
	Broken  []string `json:"broken"`
	Unknown []string `json:"unknown"` // the rules that could not be checked: not kept, not broken
	Kept    int      `json:"kept"`
}

// Told is r account by account.
func (r Report) Told() []Told {
	out := []Told{}
	for _, a := range r.Accounts {
		x := Told{Name: a.Name, Unread: a.Unread, Today: a.Day, Week: a.Week, Broken: []string{}, Unknown: []string{}}
		for _, f := range a.Findings {
			switch f.Level {
			case plan.Broken:
				x.Broken = append(x.Broken, f.Text)
			case plan.Unknown:
				x.Unknown = append(x.Unknown, f.Text)
			default:
				x.Kept++
			}
		}
		out = append(out, x)
	}
	return out
}
