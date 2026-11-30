package storage

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/mideco-tech/codex-tg/internal/model"
)

const doneArchivePageSize = 50

type doneArchivePosition struct {
	ID     string           `json:"id"`
	DoneAt model.TimeString `json:"done_at,omitempty"`
}

type datedArchiveItem struct {
	item model.DoneArchiveItem
	date time.Time
}

func compareArchiveItems(a, b datedArchiveItem) int {
	if (a.item.DoneAt == "") != (b.item.DoneAt == "") {
		if a.item.DoneAt == "" {
			return 1
		}
		return -1
	}
	if order := b.date.Compare(a.date); order != 0 {
		return order
	}
	return strings.Compare(a.item.ID, b.item.ID)
}

func (s *Store) ListDoneArchive(ctx context.Context, query, cursor string) (model.DoneArchivePage, error) {
	page := model.DoneArchivePage{Items: []model.DoneArchiveItem{}}
	var after datedArchiveItem
	if cursor != "" {
		if len(cursor) > 4096 {
			return page, fmt.Errorf("%w: invalid archive cursor", ErrTaskInvalid)
		}
		var position doneArchivePosition
		raw, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil || json.Unmarshal(raw, &position) != nil || position.ID == "" {
			return page, fmt.Errorf("%w: invalid archive cursor", ErrTaskInvalid)
		}
		after.item.ID, after.item.DoneAt = position.ID, position.DoneAt
		if position.DoneAt != "" {
			after.date, err = time.Parse(time.RFC3339Nano, string(position.DoneAt))
			if err != nil {
				return page, fmt.Errorf("%w: invalid archive cursor date", ErrTaskInvalid)
			}
		}
	}

	query = strings.TrimSpace(query)
	needle := strings.ToLower(query)
	prID, _ := model.ParseArcanumPR(query)
	explicitPR := prID != "" && query != prID
	rows, err := s.db.QueryContext(ctx, `SELECT t.id,t.version,t.title,t.done_at,t.ticket_url,(`+effectivePRSQL+`)
		FROM tasks t WHERE t.column='done'`)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	var matches []datedArchiveItem
	for rows.Next() {
		page.HasArchive = true
		var entry datedArchiveItem
		item := &entry.item
		if err := rows.Scan(&item.ID, &item.Version, &item.Title, &item.DoneAt, &item.TicketURL, &item.PRID); err != nil {
			return page, err
		}
		if prID == "" || item.PRID != prID {
			ticket := item.TicketURL
			if decoded, err := url.PathUnescape(ticket); err == nil {
				ticket = decoded
			}
			if explicitPR || !strings.Contains(strings.ToLower(item.Title), needle) && !strings.Contains(strings.ToLower(ticket), needle) {
				continue
			}
		}
		entry.date, err = time.Parse(time.RFC3339Nano, string(item.DoneAt))
		if err != nil {
			item.DoneAt = ""
		}
		if cursor == "" || compareArchiveItems(entry, after) > 0 {
			matches = append(matches, entry)
		}
	}
	if err := rows.Err(); err != nil {
		return page, err
	}
	slices.SortFunc(matches, compareArchiveItems)
	for _, entry := range matches[:min(len(matches), doneArchivePageSize)] {
		page.Items = append(page.Items, entry.item)
	}
	if len(matches) > doneArchivePageSize {
		last := page.Items[doneArchivePageSize-1]
		raw, err := json.Marshal(doneArchivePosition{ID: last.ID, DoneAt: last.DoneAt})
		if err != nil {
			return page, err
		}
		page.NextCursor = base64.RawURLEncoding.EncodeToString(raw)
	}
	return page, nil
}
