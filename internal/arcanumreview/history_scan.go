package arcanumreview

import (
	"context"
	"errors"
	"maps"
	"time"
)

const historyPageSize = 100

// A staged scan is private until both passes agree. Retain raw rows because
// SearchItem.Snapshot is derived and omitted from the JSON stored in SQLite.
type historyScan struct {
	Role    int
	Started time.Time
	Rows    []SearchItem
	Total   int
	First   map[int64]time.Time
}

func (s *historyScan) readPage(ctx context.Context, cli *CLIClient, query string, since time.Time) ([]SearchItem, error) {
	offset := len(s.Rows)
	page, err := cli.readSearchPage(ctx, query, historyPageSize, offset, personalSearchFields)
	if err != nil {
		return nil, err
	}
	total := s.Total
	if page.Total != nil {
		if *page.Total < 0 || total >= 0 && total != *page.Total {
			return nil, errHistoryPageMoved
		}
		total = *page.Total
	}
	complete, err := page.complete(historyPageSize, offset, total)
	if err != nil {
		return nil, errors.Join(errHistoryPageMoved, err)
	}

	ids := make(map[int64]bool, offset+len(page.Items))
	var last time.Time
	for _, row := range s.Rows {
		ids[row.ID] = true
		last = row.UpdatedAt
	}
	for _, row := range page.Items {
		if row.ID <= 0 || ids[row.ID] || row.UpdatedAt.IsZero() || !last.IsZero() && row.UpdatedAt.After(last) {
			return nil, errHistoryPageMoved
		}
		ids[row.ID] = true
		last = row.UpdatedAt
	}
	s.Rows = append(s.Rows, page.Items...)
	s.Total = total
	complete = complete || !since.IsZero() && !last.IsZero() && last.Before(since)
	if !complete {
		return nil, nil
	}

	if offset != 0 || s.First != nil {
		stamps := make(map[int64]time.Time, len(s.Rows))
		for _, row := range s.Rows {
			if since.IsZero() || !row.UpdatedAt.Before(since) {
				stamps[row.ID] = row.UpdatedAt
			}
		}
		if s.First == nil {
			s.First = stamps
			s.Rows = nil
			s.Total = -1
			return nil, nil
		}
		if !maps.EqualFunc(s.First, stamps, time.Time.Equal) {
			return nil, errHistoryPageMoved
		}
	}
	for i := range s.Rows {
		s.Rows[i].Snapshot = s.Rows[i].snapshot()
	}
	if s.Rows == nil {
		return []SearchItem{}, nil
	}
	return s.Rows, nil
}

var errHistoryPageMoved = errors.New("PR history changed during pagination")
