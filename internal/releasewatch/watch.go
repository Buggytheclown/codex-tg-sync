package releasewatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mideco-tech/codex-tg/internal/model"
)

const discoveryInterval = 5 * time.Minute

type Result struct {
	Primary *model.BoardRelease
	Other   []model.BoardRelease
	ProdAt  time.Time
	Error   string
}

type candidate struct {
	ref    model.BoardRelease
	number int
	prod   time.Time
}

type processView struct {
	process  Process
	refs     []candidate
	pending  bool
	observed time.Time
	err      error
}

type attempt struct {
	launch
	commits []change
	next    time.Time
	checks  int
	waiting bool
	err     error
	prod    time.Time
}

type processState struct {
	process   Process
	launches  map[int]*attempt
	revisions map[string]time.Time
	free      []change
	next      time.Time
	err       error
}

type Watch struct {
	client    client
	processes []*processState
	mu        sync.RWMutex
	results   map[string]Result
}

func New(processes []Process, ya string) *Watch { return newWatch(processes, cli{ya}) }

func newWatch(processes []Process, client client) *Watch {
	w := &Watch{client: client}
	for _, p := range processes {
		w.processes = append(w.processes, &processState{process: p, launches: map[int]*attempt{}})
	}
	return w
}

func (w *Watch) Result(pr string) Result {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.results[pr]
}

func (w *Watch) Run(ctx context.Context, demand func(context.Context) (map[string]model.BoardPRInfo, error), report func(error)) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	lastError := ""
	for ctx.Err() == nil {
		prs, err := demand(ctx)
		if err == nil {
			err = w.refresh(ctx, time.Now(), prs)
		}
		if err == nil {
			lastError = ""
		} else if err.Error() != lastError && ctx.Err() == nil {
			lastError = err.Error()
			report(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (w *Watch) refresh(ctx context.Context, now time.Time, prs map[string]model.BoardPRInfo) error {
	demand := map[string]bool{}
	for _, pr := range prs {
		if pr.Active && pr.Lifecycle == "merged" && pr.MergeCommit != "" {
			demand[pr.MergeCommit] = demand[pr.MergeCommit] || pr.ReleaseWaiting
		}
	}
	if len(demand) == 0 {
		w.mu.Lock()
		w.results = nil
		w.mu.Unlock()
		return nil
	}
	// Publish each process as soon as it returns. An unavailable process
	// cannot keep a due, confirmed deployment from the rule checker.
	views := make([]map[string]processView, len(w.processes))
	confirmed := make(map[string]time.Time)
	for i, state := range w.processes {
		views[i] = make(map[string]processView, len(demand))
		for rev := range demand {
			view := state.view(rev)
			views[i][rev] = view
			for _, ref := range view.refs {
				if !ref.prod.IsZero() && (confirmed[rev].IsZero() || ref.prod.Before(confirmed[rev])) {
					confirmed[rev] = ref.prod
				}
			}
		}
	}
	type completed struct {
		index int
		views map[string]processView
		err   error
	}
	finished := make(chan completed, len(w.processes))
	for i, state := range w.processes {
		go func() {
			state.refresh(ctx, w.client, now, demand, confirmed)
			next := make(map[string]processView, len(demand))
			for rev := range demand {
				next[rev] = state.view(rev)
			}
			finished <- completed{i, next, state.err}
		}()
	}
	var errs []error
	for range w.processes {
		done := <-finished
		views[done.index] = done.views
		results := make(map[string]Result, len(prs))
		for id, pr := range prs {
			if !pr.Active || pr.Lifecycle != "merged" || pr.MergeCommit == "" {
				continue
			}
			candidates := make([]processView, 0, len(w.processes))
			for _, current := range views {
				candidates = append(candidates, current[pr.MergeCommit])
			}
			results[id] = project(candidates)
		}
		w.mu.Lock()
		w.results = results
		w.mu.Unlock()
		if done.err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", w.processes[done.index].process.Name, done.err))
		}
	}
	return errors.Join(errs...)
}

func (s *processState) refresh(ctx context.Context, cd client, now time.Time, demand map[string]bool, confirmed map[string]time.Time) {
	newDemand, discovery := false, s.err != nil
	for rev := range demand {
		newDemand = newDemand || s.revisions[rev].IsZero()
		view := s.view(rev)
		// A complete negative snapshot obtained after a known deployment
		// excludes an earlier attempt in this process.
		prod := confirmed[rev]
		covered := !prod.IsZero() && !view.observed.Before(prod) && len(view.refs) == 0
		discovery = discovery || (view.pending && !covered)
	}
	if (newDemand || discovery) && !now.Before(s.next) {
		s.next = now.Add(discoveryInterval)
		s.err = s.discover(ctx, cd, demand)
		if s.err == nil {
			s.revisions = make(map[string]time.Time, len(demand))
			for rev := range demand {
				s.revisions[rev] = now
			}
		}
	}
	for _, a := range s.launches {
		if !a.prod.IsZero() || (terminal(a.Status) && a.checks != 0) {
			continue
		}
		match, waiting := false, false
		for rev, active := range demand {
			if contains(a.commits, rev) {
				match, waiting = true, waiting || active
			}
		}
		canceled := a.Status == "CANCELED" || a.Status == "DISPLACED"
		stageReleased := slices.ContainsFunc(a.Stages, func(stage launchStage) bool {
			return stage.ID == s.process.Stage && stage.Status == "RELEASED"
		})
		if !match || (canceled && !stageReleased) {
			continue
		}
		if waiting && !a.waiting && a.next.After(now.Add(time.Minute)) {
			a.next = now.Add(time.Minute)
		}
		a.waiting = waiting
		if now.Before(a.next) {
			continue
		}
		full, err := cd.detail(ctx, s.process, a.Number)
		a.err = err
		interval := discoveryInterval
		if err != nil {
			a.next = now.Add(interval)
			continue
		}
		if waiting && a.checks < 2 {
			interval = time.Minute << a.checks
		}
		a.checks++
		a.next = now.Add(interval)
		a.Status = full.Status
		if a.Status == "CANCELLED" {
			a.Status = "CANCELED"
		}
		a.prod = full.prodAt(s.process)
	}
}

func (s *processState) discover(ctx context.Context, cd client, demand map[string]bool) error {
	oldest := int64(0)
	for rev := range demand {
		n, err := strconv.ParseInt(strings.TrimPrefix(rev, "r"), 10, 64)
		if err != nil || !strings.HasPrefix(rev, "r") {
			oldest = 0
			break
		}
		if oldest == 0 || n < oldest {
			oldest = n
		}
	}
	p := s.process
	for cursor := 0; ; {
		page, err := cd.list(ctx, p, cursor)
		if err != nil {
			return err
		}
		for _, l := range page.Releases {
			if l.Number <= 0 || l.Version == "" || l.Status == "" {
				return errors.New("CD returned an incomplete release")
			}
			if l.Status == "CANCELLED" {
				l.Status = "CANCELED"
			}
			if l.Displacement.Displaced {
				l.Status = "DISPLACED"
			}
			a := s.launches[l.Number]
			if a == nil {
				a = &attempt{}
				s.launches[l.Number] = a
			}
			if l.Status != a.Status {
				a.checks, a.next = 0, time.Time{}
			}
			a.launch = l
			if oldest > 0 && l.Start.Commit.Revision > 0 && l.Start.Commit.Revision < oldest {
				continue
			}
			// A successful rollout has a fixed range. Earlier misses remain
			// mutable while CI can cancel and move commits between launches.
			if !a.prod.IsZero() && s.covers(demand) {
				continue
			}
			changes, err := cd.changelog(ctx, p, l.Number)
			if err != nil {
				return err
			}
			a.commits = changes
		}
		if !page.More {
			break
		}
		if page.Cursor <= 0 || cursor != 0 && page.Cursor >= cursor {
			return errors.New("CD returned an invalid release cursor")
		}
		cursor = page.Cursor
	}
	var free []change
	seen := map[freeCursor]bool{}
	for cursor := (freeCursor{}); ; {
		page, err := cd.free(ctx, p, cursor)
		if err != nil {
			return err
		}
		free = append(free, page.Commits...)
		if page.Next == nil {
			s.free = free
			break
		}
		if page.Next.Branch == "" || seen[*page.Next] {
			return errors.New("CD returned an invalid free commit cursor")
		}
		seen[*page.Next] = true
		cursor = *page.Next
	}
	return nil
}

func (s *processState) covers(demand map[string]bool) bool {
	for rev := range demand {
		if s.revisions[rev].IsZero() {
			return false
		}
	}
	return true
}

func terminal(status string) bool {
	switch status {
	case "FINISHED", "FAILED", "CANCELED", "CANCELLED", "DISPLACED":
		return true
	}
	return false
}

func contains(changes []change, rev string) bool {
	return slices.ContainsFunc(changes, func(c change) bool {
		return c.Commit.Revision > 0 && "r"+strconv.FormatInt(c.Commit.Revision, 10) == rev ||
			c.Commit.Hash != "" && c.Commit.Hash == rev
	})
}

func (s *processState) view(rev string) processView {
	p := s.process
	view := processView{process: p, err: s.err, observed: s.revisions[rev]}
	active, prod := false, false
	for _, a := range s.launches {
		if !contains(a.commits, rev) {
			continue
		}
		active = active || !terminal(a.Status) || a.checks == 0 && a.Status == "FINISHED"
		prod = prod || !a.prod.IsZero()
		view.err = errors.Join(view.err, a.err)
		view.refs = append(view.refs, candidate{
			ref:    model.BoardRelease{Key: p.key() + ":" + strconv.Itoa(a.Number), Process: p.Name, Version: a.Version, Status: strings.ToLower(a.Status), URL: releaseURL(a.URL)},
			number: a.Number, prod: a.prod,
		})
	}
	if !active && !prod && contains(s.free, rev) {
		view.refs = append(view.refs, candidate{ref: model.BoardRelease{Key: p.key(), Process: p.Name, Status: "assembling"}})
	}
	view.pending = !active && !prod
	return view
}

func project(views []processView) Result {
	type entry struct {
		candidate
		process Process
	}
	var entries []entry
	var errs []string
	out := Result{}
	for _, v := range views {
		for _, ref := range v.refs {
			entries = append(entries, entry{ref, v.process})
		}
		if v.err != nil {
			errs = append(errs, v.process.Name+": "+v.err.Error())
		}
	}
	rank := func(c candidate) int {
		switch {
		case !c.prod.IsZero():
			return 0
		case c.number == 0:
			return 2
		case !terminal(strings.ToUpper(c.ref.Status)):
			return 1
		default:
			return 3
		}
	}
	slices.SortFunc(entries, func(a, b entry) int {
		if order := cmp.Compare(rank(a.candidate), rank(b.candidate)); order != 0 {
			return order
		}
		if order := a.prod.Compare(b.prod); order != 0 {
			return order
		}
		if order := strings.Compare(a.process.ConfigPath, b.process.ConfigPath); order != 0 {
			return order
		}
		if order := strings.Compare(a.process.ID, b.process.ID); order != 0 {
			return order
		}
		return cmp.Compare(b.number, a.number)
	})
	if len(entries) > 0 {
		out.Primary, out.ProdAt = &entries[0].ref, entries[0].prod
		if !out.ProdAt.IsZero() {
			out.Primary.Status = "in production"
		}
		for _, entry := range entries[1:] {
			if entry.number > 0 {
				out.Other = append(out.Other, entry.ref)
			}
		}
	}
	out.Error = strings.Join(errs, "; ")
	return out
}
