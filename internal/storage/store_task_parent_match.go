package storage

import (
	"context"
	"database/sql"
	"strings"
	"unicode"

	"github.com/mideco-tech/codex-tg/internal/tracker"
)

// Only the first complete element of the original PR title is eligible.
func leadingPRTicket(title string) string {
	first := strings.TrimLeftFunc(title, unicode.IsSpace)
	if i := strings.IndexFunc(first, func(r rune) bool { return r == ':' || unicode.IsSpace(r) }); i >= 0 {
		first = first[:i]
	}
	key, err := tracker.Key(first)
	if err != nil {
		return ""
	}
	return key
}

// Search local metadata within the creation transaction, including archived Tasks.
// No candidate and multiple candidates are both normal unlinked outcomes.
func feedbackParentTx(ctx context.Context, tx *sql.Tx, title string) (string, error) {
	key := leadingPRTicket(title)
	if key == "" {
		return "", nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT t.id,t.ticket_url FROM tasks t
 WHERE t.card_type IN ('task','') AND t.ticket_url<>''
 AND substr(coalesce(t.source_key,''),1,7)<>'source:'
 AND NOT EXISTS(SELECT 1 FROM task_polling p WHERE p.task_id=t.id AND json_extract(p.action_json,'$.type')='create_task')`)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	parent := ""
	for rows.Next() {
		var id, ticket string
		if err := rows.Scan(&id, &ticket); err != nil {
			return "", err
		}
		candidate, err := tracker.Key(ticket)
		if err != nil || candidate != key {
			continue
		}
		if parent != "" {
			return "", nil
		}
		parent = id
	}
	return parent, rows.Err()
}
