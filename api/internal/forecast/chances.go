package forecast

// ScoreChances scores chances of one thing each, said before it was known: p[i] of happening, and whether it did. Every
// one is held against always saying `against` instead, in the record's anchor fields and its claim. It is the track
// record's own arithmetic, for other records of chances (the journal's "how sure you were").
func ScoreChances(p []float64, happened []bool, against float64) TrackRecord {
	rows := make([]resolved, len(p))
	for i := range p {
		outcome := "No"
		if happened[i] {
			outcome = "Yes"
		}
		rows[i] = resolved{shape: "binary", outcomes: []string{"Yes", "No"}, outcome: outcome, anchorP: &against,
			probs: []OutcomeP{{Outcome: "Yes", P: p[i]}, {Outcome: "No", P: 1 - p[i]}}}
	}
	return score(rows)
}
