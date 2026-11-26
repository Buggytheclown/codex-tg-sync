package releasewatch

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mideco-tech/codex-tg/internal/model"
)

type fakeCD struct {
	lists, frees, logs, details int
	status                      string
	finished                    time.Time
}

func (c *fakeCD) list(_ context.Context, p Process, cursor int) (releasePage, error) {
	c.lists++
	if cursor == 0 {
		return releasePage{Releases: []launch{{Number: 2, Version: "28", Status: c.status}}, More: true, Cursor: 2}, nil
	}
	return releasePage{Releases: []launch{{Number: 1, Version: "27", Status: "CANCELLED"}}}, nil
}

func (c *fakeCD) free(context.Context, Process, freeCursor) (freePage, error) {
	c.frees++
	return freePage{Commits: []change{{Commit: commit{Revision: 42}}}}, nil
}

func (c *fakeCD) changelog(_ context.Context, _ Process, n int) ([]change, error) {
	c.logs++
	if n == 2 && c.status == "WAITING" {
		return []change{}, nil
	}
	return []change{{Commit: commit{Revision: 42}}}, nil
}

func (c *fakeCD) detail(_ context.Context, p Process, n int) (detail, error) {
	c.details++
	return detail{Number: n, ConfigPath: p.ConfigPath, Status: c.status, Stages: []stage{{ID: "production", Status: "RELEASED", Finished: c.finished}}, Jobs: []job{{ID: "deploy", Status: "SUCCESSFUL"}}}, nil
}

func TestReconcileRechecksNegativeChangelogAndSharesReads(t *testing.T) {
	now := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	c := &fakeCD{status: "WAITING"}
	p := Process{Name: "Example", ConfigPath: "example/a.yaml", ID: "release", Stage: "production", Jobs: []string{"deploy"}}
	w := newWatch([]Process{p}, c)
	prs := map[string]model.BoardPRInfo{
		"12": {ID: "12", Active: true, Lifecycle: "merged", MergeCommit: "r42", ReleaseWaiting: true},
		"13": {ID: "13", Active: true, Lifecycle: "merged", MergeCommit: "r42", ReleaseWaiting: true},
	}
	if err := w.refresh(context.Background(), now, prs); err != nil {
		t.Fatal(err)
	}
	if got := w.Result("12"); got.Primary == nil || got.Primary.Status != "assembling" {
		t.Fatalf("%+v", got)
	}
	c.status, c.finished = "FINISHED", now.Add(3*time.Minute)
	if err := w.refresh(context.Background(), now.Add(5*time.Minute), prs); err != nil {
		t.Fatal(err)
	}
	if got := w.Result("13"); got.Primary == nil || got.Primary.Version != "28" || !got.ProdAt.Equal(c.finished) || len(got.Other) != 1 {
		t.Fatalf("%+v", got)
	}
	if c.lists != 4 || c.logs != 4 || c.details != 1 {
		t.Fatalf("lists=%d logs=%d details=%d", c.lists, c.logs, c.details)
	}
	if err := w.refresh(context.Background(), now.Add(10*time.Minute), prs); err != nil {
		t.Fatal(err)
	}
	if c.lists != 4 || c.details != 1 {
		t.Fatal("confirmed rollout caused another read")
	}
}

func TestProdNeedsStageAndEveryConfiguredJob(t *testing.T) {
	p := Process{Stage: "prod", Jobs: []string{"one", "two"}}
	d := detail{Stages: []stage{{ID: "prod", Status: "RELEASED", Finished: time.Now()}}, Jobs: []job{{ID: "one", Status: "SUCCESSFUL"}}}
	if !d.prodAt(p).IsZero() {
		t.Fatal("partial rollout qualified")
	}
	d.Jobs = append(d.Jobs, job{ID: "two", Status: "SUCCESSFUL"})
	if d.prodAt(p).IsZero() {
		t.Fatal("successful rollout did not qualify")
	}
}

func TestProjectPartialReadsKeepConfirmedRollout(t *testing.T) {
	now := time.Now()
	views := []processView{
		{process: Process{ID: "b", ConfigPath: "b/a.yaml"}, refs: []candidate{{ref: model.BoardRelease{Version: "2"}, number: 2, prod: now}}},
		{process: Process{ID: "a", ConfigPath: "a/a.yaml"}, err: errors.New("unavailable"), refs: []candidate{{ref: model.BoardRelease{Version: "1"}, number: 1, prod: now.Add(-time.Minute)}}},
	}
	got := project(views)
	if got.Primary == nil || got.Primary.Version != "1" || len(got.Other) != 1 || got.Error == "" {
		t.Fatalf("%+v", got)
	}
}
