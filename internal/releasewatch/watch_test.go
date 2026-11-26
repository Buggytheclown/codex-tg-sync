package releasewatch

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mideco-tech/codex-tg/internal/model"
	"github.com/mideco-tech/codex-tg/internal/storage"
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
		"12": {ID: "12", Active: true, Lifecycle: "merged", MergeCommit: "r42", ReleaseCheck: true},
		"13": {ID: "13", Active: true, Lifecycle: "merged", MergeCommit: "r42", ReleaseCheck: true},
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
	if c.lists != 3 || c.logs != 3 || c.details != 1 {
		t.Fatalf("lists=%d logs=%d details=%d", c.lists, c.logs, c.details)
	}
	if err := w.refresh(context.Background(), now.Add(10*time.Minute), prs); err != nil {
		t.Fatal(err)
	}
	if c.lists != 4 || c.logs != 3 || c.details != 1 {
		t.Fatal("steady-state process discovery repeated terminal launch reads")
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

type recordedCD struct {
	calls    []string
	number   int
	status   string
	revision int64
	freeRev  bool
	finished time.Time
}

func (c *recordedCD) list(_ context.Context, p Process, cursor int) (releasePage, error) {
	c.calls = append(c.calls, fmt.Sprintf("list:%s:%d", p.ID, cursor))
	return releasePage{Releases: []launch{{Number: c.number, Version: strconv.Itoa(c.number), Status: c.status}}}, nil
}
func (c *recordedCD) free(_ context.Context, p Process, _ freeCursor) (freePage, error) {
	c.calls = append(c.calls, "free:"+p.ID)
	if c.freeRev {
		return freePage{Commits: []change{{Commit: commit{Revision: 42}}}}, nil
	}
	return freePage{}, nil
}
func (c *recordedCD) changelog(_ context.Context, p Process, number int) ([]change, error) {
	c.calls = append(c.calls, fmt.Sprintf("changelog:%s:%d", p.ID, number))
	if number == 2 {
		return []change{{Commit: commit{Revision: max(c.revision, 42)}}}, nil
	}
	return nil, nil
}
func (c *recordedCD) detail(_ context.Context, p Process, number int) (detail, error) {
	c.calls = append(c.calls, fmt.Sprintf("detail:%s:%d", p.ID, number))
	return detail{Status: c.status, Stages: []stage{{ID: "prod", Status: "RELEASED", Finished: c.finished}}, Jobs: []job{{ID: "deploy", Status: "SUCCESSFUL"}}}, nil
}

func TestReleaseBudgetAndProofSurviveSQLiteRestart(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	process := Process{Name: "Example", ConfigPath: "example/a.yaml", ID: "example", Stage: "prod", Jobs: []string{"deploy"}}

	run := func(t *testing.T, unmatched bool) []string {
		db := filepath.Join(t.TempDir(), "state.sqlite")
		s, err := storage.Open(db)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { s.Close() }()
		cd := &recordedCD{number: 1, status: "FINISHED", freeRev: true}
		makeWatch := func() *Watch {
			w := newWatch([]Process{process}, cd)
			w.store = s
			return w
		}
		w := makeWatch()
		prs := map[string]model.BoardPRInfo{}
		if unmatched {
			prs["99"] = model.BoardPRInfo{ID: "99", Active: true, Lifecycle: "merged", MergeCommit: "r1", ReleaseCheck: true}
		}
		refresh := func(at time.Time) {
			t.Helper()
			if err := w.refresh(ctx, at, prs); err != nil {
				t.Fatal(err)
			}
			if got := w.Result("99"); got.Primary != nil || !got.ProdAt.IsZero() {
				t.Fatal(got)
			}
		}
		restart := func() {
			t.Helper()
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			s, err = storage.Open(db)
			if err != nil {
				t.Fatal(err)
			}
			w = makeWatch()
		}

		refresh(now)
		cd.freeRev = false
		refresh(now.Add(5 * time.Minute))
		restart()
		prs["42"] = model.BoardPRInfo{ID: "42", Outgoing: true, Lifecycle: "merged", MergeCommit: "r42"}
		refresh(now.Add(6 * time.Minute))
		if got := w.Result("42"); got.Primary == nil || got.Primary.Status != "assembling" {
			t.Fatal(got)
		}
		if len(cd.calls) != 5 {
			t.Fatal(cd.calls)
		}

		cd.number, cd.finished = 2, now.Add(7*time.Minute)
		restart()
		refresh(now.Add(40 * time.Minute))
		if got := w.Result("42"); got.Primary == nil || got.Primary.Version != "2" || !got.ProdAt.Equal(cd.finished) {
			t.Fatal(got)
		}
		restart()
		refresh(now.Add(41 * time.Minute))
		if got := w.Result("42"); !got.ProdAt.Equal(cd.finished) {
			t.Fatal(got)
		}
		refresh(now.Add(45 * time.Minute))
		want := []string{"list:example:0", "changelog:example:1", "free:example",
			"list:example:0", "free:example",
			"list:example:0", "changelog:example:2", "free:example", "detail:example:2",
			"list:example:0", "free:example"}
		if !slices.Equal(cd.calls, want) {
			t.Fatalf("calls %v, want %v", cd.calls, want)
		}
		return cd.calls
	}
	if base, added := run(t, false), run(t, true); !slices.Equal(base, added) {
		t.Fatal(base, added)
	}
}

func TestIncompleteTerminalDetailKeepsKnownProjectingAndRetries(t *testing.T) {
	now := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	p := Process{Name: "Example", ConfigPath: "example/a.yaml", ID: "example", Stage: "prod", Jobs: []string{"deploy"}}
	w := newWatch([]Process{p}, &recordedCD{})
	cd := w.client.(*recordedCD)
	cd.number, cd.status = 2, "RUNNING"
	prs := map[string]model.BoardPRInfo{"42": {Active: true, Lifecycle: "merged", MergeCommit: "r42"}}
	if err := w.refresh(context.Background(), now, prs); err != nil {
		t.Fatal(err)
	}
	if got := w.Result("42"); got.Primary == nil || got.PendingProd {
		t.Fatal(got)
	}
	cd.status = "FINISHED"
	if err := w.refresh(context.Background(), now.Add(5*time.Minute), prs); err == nil {
		t.Fatal("accepted incomplete terminal details")
	}
	if got := w.Result("42"); got.Primary == nil || got.PendingProd || !got.ProdAt.IsZero() {
		t.Fatal(got)
	}
	cd.finished = now.Add(3 * time.Minute)
	if err := w.refresh(context.Background(), now.Add(10*time.Minute), prs); err != nil {
		t.Fatal(err)
	}
	if got := w.Result("42"); !got.ProdAt.Equal(cd.finished) {
		t.Fatal(got)
	}
	empty := detail{Stages: []stage{}}
	if !empty.completeProductionFacts(p, []launchStage{}) || empty.completeProductionFacts(p, []launchStage{{ID: "prod", Status: "RELEASED"}}) {
		t.Fatal("absent stage and incomplete stage disagreed")
	}
}

type processCD map[string]*recordedCD

func (c processCD) list(ctx context.Context, p Process, cursor int) (releasePage, error) {
	return c[p.ID].list(ctx, p, cursor)
}
func (c processCD) free(ctx context.Context, p Process, cursor freeCursor) (freePage, error) {
	return c[p.ID].free(ctx, p, cursor)
}
func (c processCD) changelog(ctx context.Context, p Process, n int) ([]change, error) {
	return c[p.ID].changelog(ctx, p, n)
}
func (c processCD) detail(ctx context.Context, p Process, n int) (detail, error) {
	return c[p.ID].detail(ctx, p, n)
}

func TestReleaseCallsSharedByLaunchEveryFiveMinutes(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	cd := processCD{
		"skills":   {number: 2, status: "RUNNING", revision: 42},
		"backend":  {number: 2, status: "RUNNING", revision: 43},
		"frontend": {number: 2, status: "RUNNING", revision: 44},
	}
	var processes []Process
	for _, id := range []string{"skills", "backend", "frontend"} {
		processes = append(processes, Process{ID: id, ConfigPath: "example/" + id + "/a.yaml", Name: id, Stage: "prod", Jobs: []string{"deploy"}})
	}
	w := newWatch(processes, cd)
	prs := map[string]model.BoardPRInfo{"13": {Active: true, ReleaseCheck: true, Lifecycle: "merged", MergeCommit: "r43"}}
	for id := 1; id <= 10; id++ {
		prs[strconv.Itoa(id)] = model.BoardPRInfo{Active: true, ReleaseCheck: true, Lifecycle: "merged", MergeCommit: "r42"}
	}
	if err := w.refresh(ctx, now, prs); err != nil {
		t.Fatal(err)
	}
	for _, p := range cd {
		p.calls = nil
	}
	for _, minutes := range []int{1, 2, 5} {
		if err := w.refresh(ctx, now.Add(time.Duration(minutes)*time.Minute), prs); err != nil {
			t.Fatal(err)
		}
		if minutes < 5 {
			for _, p := range cd {
				if len(p.calls) > 0 {
					t.Fatal(p.calls)
				}
			}
		}
	}
	for id, p := range cd {
		want := []string{"list:" + id + ":0", "free:" + id}
		if id != "frontend" {
			want = append(want, "detail:"+id+":2")
		}
		if !slices.Equal(p.calls, want) {
			t.Fatal(p.calls, want)
		}
	}
}

func TestBoardReleaseLinks(t *testing.T) {
	const timeline = "https://a.yandex-team.ru/services/example/ci/releases/timeline?dir=services%2Fexample&id=release&tenant=arcadia"
	config := `[{"name":"Example Release","config_path":"services/example/a.yaml","release_id":"release","prod_stage":"prod","prod_jobs":["deploy"],"timeline_url":"` + timeline + `"}]`
	for _, modified := range []string{
		strings.Replace(config, "a.yandex-team.ru", "example.org", 1),
		strings.Replace(config, "id=release", "id=other", 1),
		strings.Replace(config, "releases/timeline", "releases/flow", 1),
	} {
		if _, err := ParseConfig(modified); err == nil {
			t.Fatal(modified)
		}
	}
	processes, err := ParseConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	state := newWatch(processes, nil).processes[0]
	state.Free["r1"] = true
	state.Launches[27] = &attempt{launch: launch{Number: 27, Version: "26", Status: "RUNNING"}, Commits: []change{{Commit: commit{Revision: 2}}}}
	assembling := state.view("r1").refs[0].ref
	if assembling.Process != "Example Release" || assembling.URL != timeline {
		t.Fatal(assembling)
	}
	numbered := state.view("r2").refs[0].ref
	if want := "https://a.yandex-team.ru/services/example/ci/releases/flow?dir=services%2Fexample&id=release&tenant=arcadia&version=26"; numbered.URL != want {
		t.Fatalf("got %q, want %q", numbered.URL, want)
	}
	state.Launches[27].URL = "https://arcanum.yandex-team.ru/services/example/ci/releases/flow?version=26"
	if got := state.view("r2").refs[0].ref.URL; got != state.Launches[27].URL {
		t.Fatal(got)
	}
}
