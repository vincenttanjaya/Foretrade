package journal

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
)

// AppendNote adds text under what userID already wrote about one of their own paper trades, and never replaces it:
// it is for a program that writes on the user's behalf, which may not have read the note first.
func (s *Service) AppendNote(ctx context.Context, userID, tradeID, text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return &app.BadRequest{Msg: "The note is empty."}
	}
	if !strings.HasPrefix(tradeID, "p_") {
		return &app.BadRequest{Msg: "Only a paper trade's note can be written this way."}
	}
	h, err := s.load(ctx, userID, Paper)
	if err != nil {
		return err
	}
	if h.find(tradeID) == nil {
		return app.ErrNotFound
	}
	if utf8.RuneCountInString(text) > maxNoteText {
		return tooLong()
	}
	// In one statement, so that two notes at once both land.
	tag, err := s.d.DB.Exec(ctx, `
		insert into journal_notes as n (user_id, trade_id, text) values ($1, $2, $3)
		on conflict (user_id, trade_id) do update set updated_at = clock_timestamp(),
			text = case when n.text = '' then excluded.text else n.text || E'\n' || excluded.text end
		where char_length(n.text) + 1 + char_length(excluded.text) <= $4`, userID, tradeID, text, maxNoteText)
	if err == nil && tag.RowsAffected() == 0 {
		return tooLong()
	}
	return err
}

func tooLong() error {
	return &app.BadRequest{Msg: fmt.Sprintf("A trade's note can have at most %d characters in all.", maxNoteText)}
}
