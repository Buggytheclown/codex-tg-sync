package storage

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/mideco-tech/codex-tg/internal/model"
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

const fixCandidatePrefix = "board.fix.candidate."

func (s *Store) FixNameCandidate(ctx context.Context, id string) (model.FixNameCandidate, error) {
	var candidate model.FixNameCandidate
	raw, err := s.GetState(ctx, fixCandidatePrefix+id)
	if err == nil && raw != "" {
		err = json.Unmarshal([]byte(raw), &candidate)
	}
	return candidate, err
}

func saveFixNameCandidateTx(ctx context.Context, tx *sql.Tx, id string, candidate model.FixNameCandidate) error {
	if candidate.Ticket == "" {
		return nil
	}
	raw, err := json.Marshal(candidate)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO daemon_state(key,value,updated_at) VALUES (?,?,?) ON CONFLICT(key) DO NOTHING`, fixCandidatePrefix+id, string(raw), model.NowString())
	return err
}

// A unique local Task supplies the title for the fix chat. This read creates
// no relationship between the cards and includes Tasks already in Done.
func feedbackNameTx(ctx context.Context, tx *sql.Tx, title string) (model.FixNameCandidate, error) {
	key := leadingPRTicket(title)
	if key == "" {
		return model.FixNameCandidate{}, nil
	}
	first := strings.TrimLeftFunc(title, unicode.IsSpace)
	fallback := ""
	if i := strings.IndexFunc(first, func(r rune) bool { return r == ':' || unicode.IsSpace(r) }); i >= 0 {
		fallback = strings.TrimLeftFunc(first[i:], func(r rune) bool { return r == ':' || unicode.IsSpace(r) })
	}
	candidate := model.FixNameCandidate{Ticket: key, Title: fallback}
	rows, err := tx.QueryContext(ctx, `SELECT t.title,t.ticket_url FROM tasks t
 WHERE t.card_type IN ('task','') AND t.ticket_url<>''
 AND substr(coalesce(t.source_key,''),1,7)<>'source:'
 AND NOT EXISTS(SELECT 1 FROM task_polling p WHERE p.task_id=t.id AND json_extract(p.action_json,'$.type')='create_task')`)
	if err != nil {
		return candidate, err
	}
	defer rows.Close()
	found := false
	for rows.Next() {
		var name, ticket string
		if err := rows.Scan(&name, &ticket); err != nil {
			return candidate, err
		}
		if match, err := tracker.Key(ticket); err != nil || match != key {
			continue
		}
		if found {
			candidate.Title = fallback
			return candidate, nil
		}
		found = true
		candidate.Title = name
	}
	return candidate, rows.Err()
}

func (s *Store) migrateFixNameCandidates(ctx context.Context) error {
	const migrationKey = "board.fix.candidate-migration"
	done, err := s.GetState(ctx, migrationKey)
	if err != nil || done == "1" {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT pr.id,p.title,p.ticket_url FROM tasks pr JOIN tasks p ON p.id=pr.parent_task_id
 WHERE pr.card_type='pr' AND pr.source_key LIKE 'arcanum_changes:%'`)
	if err != nil {
		return err
	}
	defer rows.Close()
	candidates := map[string]model.FixNameCandidate{}
	for rows.Next() {
		var id, title, ticket string
		if err := rows.Scan(&id, &title, &ticket); err != nil {
			return err
		}
		if key, err := tracker.Key(ticket); err == nil {
			candidates[id] = model.FixNameCandidate{Ticket: key, Title: title}
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	for id, candidate := range candidates {
		if err := saveFixNameCandidateTx(ctx, tx, id, candidate); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO daemon_state(key,value,updated_at) VALUES (?,'1',?) ON CONFLICT(key) DO NOTHING`, migrationKey, model.NowString()); err != nil {
		return err
	}
	return tx.Commit()
}
