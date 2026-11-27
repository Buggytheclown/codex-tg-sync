package releasewatch

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mideco-tech/codex-tg/internal/model"
)

const discoveryInterval = 5 * time.Minute

type Result struct {
	Primary     *model.BoardRelease
	Other       []model.BoardRelease
	ProdAt      time.Time
	PendingProd bool
	Error       string
}

type candidate struct {
	ref         model.BoardRelease
	number      int
	prod        time.Time
	pendingProd bool
}

type processView struct {
	process Process
	refs    []candidate
	err     error
}

type attempt struct {
	launch
	Commits    []change
	Prod       time.Time
	Final      bool
	Historical bool
}

type processSnapshot struct {
	Launches    map[int]*attempt
	Free        map[string]bool
	Head        int
	Initialized bool
	Next        time.Time
}

type processState struct {
	process Process
	processSnapshot
	loaded bool
	err    error
}

type stateStore interface {
	GetState(context.Context, string) (string, error)
	SetState(context.Context, string, string) error
}

type Watch struct {
	client    client
	store     stateStore
	processes []*processState
	mu        sync.RWMutex
	results   map[string]Result
}

func New(processes []Process, ya string, store stateStore, observe func(ReadEvent)) *Watch {
	w := newWatch(processes, cli{ya: ya, observe: observe})
	w.store = store
	return w
}

func newWatch(processes []Process, client client) *Watch {
	w := &Watch{client: client}
	for _, p := range processes {
		w.processes = append(w.processes, &processState{process: p, processSnapshot: processSnapshot{Launches: map[int]*attempt{}, Free: map[string]bool{}}})
	}
	return w
}

func (w *Watch) Result(pr string) Result {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.results[pr]
}

// Results returns one published projection for the entire board.
func (w *Watch) Results() map[string]Result {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.results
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
	eligible := make(map[string]bool)
	revisions := make(map[string]bool)
	for _, pr := range prs {
		if pr.Lifecycle == "merged" && pr.MergeCommit != "" {
			revisions[pr.MergeCommit] = true
			if pr.Outgoing || pr.Active {
				eligible[pr.MergeCommit] = true
			}
		}
	}
	type completed struct {
		index int
		views map[string]processView
		err   error
	}
	views := make([]map[string]processView, len(w.processes))
	for i, state := range w.processes {
		views[i] = make(map[string]processView, len(revisions))
		if err := state.load(ctx, w.store); err != nil {
			state.err = err
		}
		for rev := range revisions {
			views[i][rev] = state.view(rev)
		}
	}
	publish := func() {
		results := make(map[string]Result, len(prs))
		for id, pr := range prs {
			if pr.Lifecycle != "merged" || pr.MergeCommit == "" {
				continue
			}
			candidates := make([]processView, 0, len(views))
			for _, view := range views {
				candidates = append(candidates, view[pr.MergeCommit])
			}
			results[id] = project(candidates)
		}
		w.mu.Lock()
		w.results = results
		w.mu.Unlock()
	}
	publish()
	finished := make(chan completed, len(w.processes))
	for i, state := range w.processes {
		go func() {
			if state.loaded {
				state.refresh(ctx, w.client, w.store, now, eligible)
			}
			next := make(map[string]processView, len(revisions))
			for rev := range revisions {
				next[rev] = state.view(rev)
			}
			finished <- completed{i, next, state.err}
		}()
	}
	var errs []error
	for range w.processes {
		done := <-finished
		views[done.index] = done.views
		publish()
		if done.err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", w.processes[done.index].process.Name, done.err))
		}
	}
	return errors.Join(errs...)
}

func (s *processState) stateKey() string {
	scope, _ := json.Marshal([]any{s.process.key(), s.process.Stage, s.process.Jobs})
	return "cd.process.v1." + string(scope)
}

func (s *processState) load(ctx context.Context, store stateStore) error {
	if s.loaded {
		return nil
	}
	if store != nil {
		raw, err := store.GetState(ctx, s.stateKey())
		if err != nil {
			return err
		}
		if raw != "" {
			var snapshot processSnapshot
			if err := json.Unmarshal([]byte(raw), &snapshot); err != nil {
				return err
			}
			s.processSnapshot = snapshot
		}
	}
	s.loaded = true
	return nil
}

func (s *processState) save(ctx context.Context, store stateStore) error {
	if store == nil {
		return nil
	}
	data, err := json.Marshal(s.processSnapshot)
	if err != nil {
		return err
	}
	return store.SetState(ctx, s.stateKey(), string(data))
}

func (s *processState) refresh(ctx context.Context, cd client, store stateStore, now time.Time, eligible map[string]bool) {
	if now.Before(s.Next) {
		return
	}
	s.Next = now.Add(discoveryInterval)
	if err := s.save(ctx, store); err != nil {
		s.err = err
		return
	}
	previous := s.processSnapshot
	s.Launches = make(map[int]*attempt, len(previous.Launches))
	for id, a := range previous.Launches {
		copy := *a
		s.Launches[id] = &copy
	}
	s.Free = maps.Clone(previous.Free)
	s.err = s.discover(ctx, cd)
	if s.err != nil {
		s.processSnapshot = previous
		return
	}
	var errs []error
	for _, a := range s.Launches {
		if a.Final || !a.Prod.IsZero() {
			continue
		}
		if (a.Status == "CANCELED" || a.Status == "DISPLACED") && !slices.ContainsFunc(a.Stages, func(stage launchStage) bool {
			return stage.ID == s.process.Stage && stage.Status == "RELEASED"
		}) {
			a.Final = true
			continue
		}
		if !slices.ContainsFunc(a.Commits, func(c change) bool {
			return eligible[c.Commit.Hash] || c.Commit.Revision > 0 && eligible["r"+strconv.FormatInt(c.Commit.Revision, 10)]
		}) {
			continue
		}
		full, err := cd.detail(ctx, s.process, a.Number)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		a.Prod = full.prodAt(s.process)
		if terminal(a.Status) && terminal(full.Status) {
			a.Final = full.completeProductionFacts(s.process, a.Stages)
			if !a.Final {
				errs = append(errs, fmt.Errorf("launch %d has incomplete production details", a.Number))
			}
		}
	}
	if err := s.save(ctx, store); err != nil {
		s.processSnapshot = previous
		errs = append(errs, err)
	}
	s.err = errors.Join(errs...)
}

func (s *processState) discover(ctx context.Context, cd client) error {
	boundary := s.Head
	for number, a := range s.Launches {
		if !terminal(a.Status) && number < boundary {
			boundary = number
		}
	}
	observed := make(map[int]launch)
	head, invalidatedAfter := s.Head, 0
	for cursor := 0; ; {
		page, err := cd.list(ctx, s.process, cursor)
		if err != nil {
			return err
		}
		reached := false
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
			if l.Number < boundary {
				reached = true
				continue
			}
			if old := s.Launches[l.Number]; (l.Status == "CANCELED" || l.Status == "DISPLACED") && (old == nil || old.Status != l.Status) &&
				(invalidatedAfter == 0 || l.Number < invalidatedAfter) {
				invalidatedAfter = l.Number
			}
			observed[l.Number] = l
			head = max(head, l.Number)
		}
		if reached || !page.More || boundary > 0 && page.Cursor == boundary && observed[boundary].Number != 0 {
			break
		}
		if page.Cursor <= 0 || cursor != 0 && page.Cursor >= cursor {
			return errors.New("CD returned an invalid release cursor")
		}
		cursor = page.Cursor
	}
	updates := make(map[int]*attempt)
	for number, l := range observed {
		old := s.Launches[number]
		if old != nil && reflect.DeepEqual(old.launch, l) && (invalidatedAfter == 0 || number <= invalidatedAfter) {
			continue
		}
		changes, err := cd.changelog(ctx, s.process, number)
		if err != nil {
			return err
		}
		next := &attempt{launch: l, Commits: changes, Historical: !s.Initialized && terminal(l.Status)}
		if old != nil {
			next.Prod = old.Prod
			next.Historical = old.Historical
			next.Final = old.Final && old.Status == l.Status && slices.Equal(old.Commits, changes)
		}
		updates[number] = next
	}
	free := make(map[string]bool)
	seen := map[freeCursor]bool{}
	for cursor := (freeCursor{}); ; {
		page, err := cd.free(ctx, s.process, cursor)
		if err != nil {
			return err
		}
		for _, c := range page.Commits {
			if c.Commit.Revision > 0 {
				free["r"+strconv.FormatInt(c.Commit.Revision, 10)] = true
			}
			if c.Commit.Hash != "" {
				free[c.Commit.Hash] = true
			}
		}
		if page.Next == nil {
			break
		}
		if page.Next.Branch == "" || seen[*page.Next] {
			return errors.New("CD returned an invalid free commit cursor")
		}
		seen[*page.Next] = true
		cursor = *page.Next
	}
	for number, launch := range updates {
		s.Launches[number] = launch
	}
	for rev := range free {
		s.Free[rev] = true
	}
	for _, l := range s.Launches {
		if l.Status == "CANCELED" || l.Status == "DISPLACED" {
			continue
		}
		for _, c := range l.Commits {
			if c.Commit.Revision > 0 {
				delete(s.Free, "r"+strconv.FormatInt(c.Commit.Revision, 10))
			}
			delete(s.Free, c.Commit.Hash)
		}
	}
	s.Head = head
	s.Initialized = true
	return nil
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
	view := processView{process: p, err: s.err}
	active, prod := false, false
	for _, a := range s.Launches {
		if !contains(a.Commits, rev) {
			continue
		}
		active = active || !terminal(a.Status) || !a.Final && a.Status == "FINISHED"
		prod = prod || !a.Prod.IsZero()
		view.refs = append(view.refs, candidate{
			ref:    model.BoardRelease{Key: p.key() + ":" + strconv.Itoa(a.Number), Process: p.Name, Version: a.Version, Status: strings.ToLower(a.Status), URL: p.boardURL(a.URL, a.Version)},
			number: a.Number, prod: a.Prod, pendingProd: a.Historical && a.Status == "FINISHED" && !a.Final && a.Prod.IsZero(),
		})
	}
	if !active && !prod && s.Free[rev] {
		view.refs = append(view.refs, candidate{ref: model.BoardRelease{Key: p.key(), Process: p.Name, Status: "assembling", URL: p.TimelineURL}})
	}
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
		out.PendingProd = entries[0].pendingProd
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
