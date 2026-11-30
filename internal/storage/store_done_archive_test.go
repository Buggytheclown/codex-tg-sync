package storage

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/mideco-tech/codex-tg/internal/model"
)

func TestDoneArchiveSearchAndContinuation(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	read := func(query, cursor string) model.DoneArchivePage {
		t.Helper()
		page, err := store.ListDoneArchive(ctx, query, cursor)
		if err != nil {
			t.Fatal(err)
		}
		return page
	}
	if page := read("missing", ""); page.HasArchive || len(page.Items) != 0 {
		t.Fatalf("archive is empty: %+v", page)
	}
	add := func(id, title, date, pr, ticket string) {
		t.Helper()
		_, err := store.db.Exec(`INSERT INTO tasks
			(id,title,description,column,task_config_json,created_at,updated_at,done_at,linked_pr_id,ticket_url,version)
			VALUES (?,?,'','done','{}','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z',?,?,?,1)`,
			id, title, date, pr, ticket)
		if err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 49; i++ {
		add(fmt.Sprintf("first-%02d", i), "Current item", "2026-02-01T00:00:00.000000002Z", "142", "")
	}
	add("boundary", "First tied item", "2026-02-01T00:00:00.000000001Z", "", "")
	add("older", "Second tied item", "2026-02-01T00:00:00.000000001Z", "", "")
	add("unknown", "Завершённая задача", "unrecorded", "42", "https://st.yandex-team.ru/ISSUE-7")
	first := read("", "")
	if len(first.Items) != 50 || first.Items[0].ID != "first-00" || first.Items[49].ID != "boundary" || first.NextCursor == "" {
		t.Fatalf("bad first page: %d items, cursor %q", len(first.Items), first.NextCursor)
	}
	if _, err := store.db.Exec(`UPDATE tasks SET column='todo',done_at='' WHERE id='boundary'`); err != nil {
		t.Fatal(err)
	}
	add("new", "Completed after first page", "2026-03-01T00:00:00Z", "", "")
	next := read("", first.NextCursor)
	if len(next.Items) != 2 || next.Items[0].ID != "older" || next.Items[1].ID != "unknown" ||
		next.Items[1].DoneAt != "" || next.NextCursor != "" {
		t.Fatalf("bad continuation: %+v", next)
	}
	for _, query := range []string{" ЗАВЕРШЁННАЯ ", "issue-7", "#42", "42", "https://a.yandex-team.ru/review/42"} {
		items := read(query, "").Items
		if len(items) != 1 || items[0].ID != "unknown" || items[0].PRID != "42" {
			t.Errorf("query %q: %+v", query, items)
		}
	}
	if page := read("missing", ""); !page.HasArchive || len(page.Items) != 0 {
		t.Fatalf("non-matching query: %+v", page)
	}
	if _, err := store.ListDoneArchive(ctx, "", "invalid"); !errors.Is(err, ErrTaskInvalid) {
		t.Fatalf("invalid cursor error: %v", err)
	}
	current, err := store.ListTaskCards(ctx)
	if err != nil || len(current) != 1 || current[0].ID != "boundary" {
		t.Fatalf("active cards: %+v, error %v", current, err)
	}
	ids := func() []string {
		var out []string
		for _, item := range read("#142", "").Items {
			out = append(out, item.ID)
		}
		return out
	}()
	if len(ids) != 49 || !slices.IsSorted(ids) {
		t.Fatalf("same-time ties: %v", ids)
	}
}
