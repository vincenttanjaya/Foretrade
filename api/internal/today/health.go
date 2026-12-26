package today

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/alerts"
	"github.com/vincenttanjaya/Foretrade/api/internal/backups"
	"github.com/vincenttanjaya/Foretrade/api/internal/bell"
)

// The watching itself: whether alerts reach the user, and whether the server's
// data would survive its disk.

// unwatched are the bell's kinds about that, and about who can use the account. They ask for something to be done, and are about no account.
var unwatched = map[string]bool{"server_gap": true, "delivery_failed": true, "delivery_stopped": true, bell.AccessToken: true}

// delivery is each channel with messages it could not hand over yet.
func (s *Service) delivery(ctx context.Context, userID string, now time.Time) (Found, error) {
	list, err := alerts.Stuck(ctx, s.d.DB, userID)
	if err != nil {
		return Found{}, err
	}
	var out Found
	for _, c := range list {
		waiting := "1 message is waiting and will be tried again."
		if c.Waiting != 1 {
			waiting = fmt.Sprintf("%d messages are waiting and will be tried again.", c.Waiting)
		}
		out.Items = append(out.Items, Item{Key: "channel:" + c.Channel, Kind: "delivery_failed", Level: Careful, Rank: 15, At: c.FailedAt,
			Text: "Notifications are not getting through " + c.Where, Detail: strings.TrimSpace(c.Error + " " + waiting), Action: &Action{"Open the settings", "/account#notifications"}})
	}
	return out, nil
}

// backup tells an admin, who runs the server, that its last backup is old.
func (s *Service) backup(ctx context.Context, userID string, now time.Time) (Found, error) {
	var admin bool
	if err := s.d.DB.QueryRow(ctx, "select exists (select 1 from users where id = $1 and role = 'admin')", userID).Scan(&admin); err != nil || !admin {
		return Found{}, err
	}
	b, err := backups.Read(ctx, s.d.DB, now)
	if err != nil {
		return Found{}, err
	}
	return Found{Items: backupItems(b, now)}, nil
}

func backupItems(b backups.Status, now time.Time) []Item {
	i := Item{Key: "backup", Kind: "backup", Level: Careful, Rank: 40, At: b.LastAt}
	do := "Run scripts/backup.sh on the server, or turn on the nightly backup (README)."
	switch b.Problem {
	case backups.Never:
		i.Text = "No backup of this server is known"
	case backups.Failed:
		i.Text, do = "The last backup of this server failed", "Look at why: docker compose logs backup, or run scripts/backup.sh on the server."
	case backups.Old:
		i.Text = fmt.Sprintf("The last backup of this server is %d days old", int(now.Sub(*b.LastAt)/day))
		if b.Nightly {
			do = "The nightly backup has stopped. On the server: docker compose ps backup."
		}
	default:
		return nil
	}
	i.Detail = do + " A backup does not hold .env: keep a copy of that file yourself."
	return []Item{i}
}
