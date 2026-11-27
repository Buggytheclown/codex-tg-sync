package arcanumreview

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mideco-tech/codex-tg/internal/model"
)

type PersonalPR struct {
	Release         *model.BoardRelease  `json:"release,omitempty"`
	OtherReleases   []model.BoardRelease `json:"other_releases,omitempty"`
	ReleaseInactive bool                 `json:"release_inactive,omitempty"`
	ReleaseError    string               `json:"release_error,omitempty"`
	ID              string               `json:"id"`
	URL             string               `json:"url,omitempty"`
	Summary         string               `json:"summary"`
	Author          string               `json:"author,omitempty"`
	UpdatedAt       *time.Time           `json:"updated_at,omitempty"`
	Issues          []string             `json:"issues"`
	Reviewers       []PersonalReviewer   `json:"reviewers,omitempty"`
	CommonStatus    string               `json:"common_status"`
	Label           string               `json:"label"`
	Lifecycle       string               `json:"lifecycle,omitempty"`
	Outgoing        bool                 `json:"outgoing,omitempty"`
	Assigned        bool                 `json:"assigned,omitempty"`
}

type PersonalReviewer struct {
	Name   string `json:"name"`
	Action string `json:"action,omitempty"`
}

type PersonalPRList struct {
	Items       []PersonalPR `json:"items"`
	Status      string       `json:"status"`
	LastSuccess string       `json:"last_success_at,omitempty"`
}

type PersonalBoard struct {
	ReleasesEnabled   bool           `json:"releases_enabled,omitempty"`
	Outgoing          PersonalPRList `json:"outgoing"`
	Assigned          PersonalPRList `json:"assigned"`
	Linked            []PersonalPR   `json:"linked"`
	HiddenMergedIDs   []string       `json:"hidden_merged_ids,omitempty"`
	TicketMatchNotice string         `json:"ticket_match_notice,omitempty"`
}

type savedPersonalSearch struct {
	Items   []PersonalPR `json:"items"`
	Missing []string     `json:"missing,omitempty"`
	At      time.Time    `json:"at"`
}

// ConfigurePersonalBoard is called before the reader and HTTP server start.
func (r *SharedReader) ConfigurePersonalBoard(login string) {
	login = strings.TrimSpace(login)
	if loginPattern.MatchString(login) {
		r.personalLogin = login
		r.personalStarted = r.now()
		r.personalOutgoing = outgoingQuery(login)
		r.personalAssigned = AssignedQuery(login)
	}
}

func outgoingQuery(login string) string {
	return "open(true);author_or_coauthor(" + login + ")"
}

func (r *SharedReader) isPersonalSearch(query string) bool {
	return query != "" && (query == r.personalOutgoing || query == r.personalAssigned)
}

func personalSearchKey(query string) string {
	return "arc.personal-board." + queryKey(query)
}

func (r *SharedReader) loadPersonalSearch(ctx context.Context, query string) (savedPersonalSearch, error) {
	var saved savedPersonalSearch
	data, err := r.store.GetState(ctx, personalSearchKey(query))
	if err == nil && data != "" {
		err = json.Unmarshal([]byte(data), &saved)
		for i := range saved.Items {
			row := &saved.Items[i]
			if raw, legacy := strings.CutPrefix(row.Label, "Unknown · "); legacy {
				row.Label = model.PRStatusLabel(row.Lifecycle, raw)
			}
		}
	}
	return saved, err
}

func (r *SharedReader) savePersonalSearch(ctx context.Context, query string, result SearchResult, at time.Time) error {
	if !result.Complete {
		return errors.New("incomplete personal PR search")
	}
	next := savedPersonalSearch{Items: make([]PersonalPR, 0, len(result.Items)), At: at}
	found := make(map[string]bool, len(result.Items))
	for _, item := range result.Items {
		if item.UpdatedAt.IsZero() || item.Summary == "" {
			return errors.New("incomplete personal PR metadata")
		}
		row := PersonalPR{ID: strconv.FormatInt(item.ID, 10), URL: item.URL, Summary: item.Summary,
			Author: item.Author.Name, Issues: item.Issues, UpdatedAt: &item.UpdatedAt, Lifecycle: item.Snapshot.Status,
			CommonStatus: item.Snapshot.CommonStatus}
		if item.Status == "draft" && row.CommonStatus == "" {
			row.CommonStatus = "draft"
		}
		row.Label = model.PRStatusLabel(item.Lifecycle, row.CommonStatus)
		for _, reviewer := range item.Reviewers {
			name := reviewer.User.Name
			if name == "" {
				name = reviewer.System.Name
			}
			if name != "" {
				row.Reviewers = append(row.Reviewers, PersonalReviewer{Name: name, Action: reviewer.Action})
			}
		}
		found[row.ID] = true
		next.Items = append(next.Items, row)
	}
	previous, err := r.loadPersonalSearch(ctx, query)
	if err != nil {
		return err
	}
	if board, ok := r.store.(linkedBoardStore); ok {
		ids := make([]string, 0, len(next.Items)+len(previous.Items))
		for _, row := range next.Items {
			ids = append(ids, row.ID)
		}
		for _, row := range previous.Items {
			ids = append(ids, row.ID)
		}
		if err := board.SaveBoardPRMembership(ctx, personalSearchKey(query), ids); err != nil {
			return err
		}
		// Preserve the last header of a newly missing linked PR during lookup.
		if len(previous.Items) > 0 {
			facts, err := board.BoardPRs(ctx, nil, "", "")
			if err != nil {
				return err
			}
			for _, row := range previous.Items {
				info := facts[row.ID]
				if found[row.ID] || !info.Active || info.Summary != "" || info.Lifecycle == "merged" {
					continue
				}
				saved := model.BoardPRInfo{ID: row.ID, Lifecycle: "open", Summary: row.Summary, URL: row.URL, Author: row.Author, ObservedAt: previous.At}
				if row.UpdatedAt != nil {
					saved.UpdatedAt = *row.UpdatedAt
				}
				if err := board.PublishBoardPR(ctx, saved); err != nil {
					return err
				}
			}
		}
	}
	if result.Pages > 1 {
		// Offset pages can shift during a scan with no observable count change.
		// Keep an absent row until a second complete scan agrees.
		for _, item := range previous.Items {
			if !found[item.ID] && !slices.Contains(previous.Missing, item.ID) {
				next.Items = append(next.Items, item)
				next.Missing = append(next.Missing, item.ID)
			}
		}
	}
	data, err := json.Marshal(next)
	if err != nil {
		return err
	}
	return r.store.SetState(ctx, personalSearchKey(query), string(data))
}

func (r *SharedReader) personalList(ctx context.Context, query string) (PersonalPRList, error) {
	list := PersonalPRList{Status: "disabled", Items: []PersonalPR{}}
	if query == "" {
		return list, nil
	}
	saved, err := r.loadPersonalSearch(ctx, query)
	if err != nil {
		list.Status = "error"
		return list, err
	}
	r.mu.Lock()
	attempt, tried := r.searches[query]
	failed := r.personalFailures[query]
	r.mu.Unlock()
	if saved.At.IsZero() {
		list.Status = "loading"
		if failed {
			list.Status = "error"
		}
		return list, nil
	}
	list.Items = saved.Items
	list.LastSuccess = saved.At.Format(time.RFC3339Nano)
	list.Status = "current"
	if !tried || failed || len(saved.Missing) > 0 || r.now().Sub(saved.At) > 2*SearchInterval || saved.At.Before(attempt.finished) {
		list.Status = "stale"
	}
	return list, nil
}

// PersonalBoard reads the persisted projections. It never schedules network IO.
func (r *SharedReader) PersonalBoard(ctx context.Context, tracked ...string) (PersonalBoard, error) {
	outgoing, outgoingErr := r.personalList(ctx, r.personalOutgoing)
	assigned, assignedErr := r.personalList(ctx, r.personalAssigned)
	if outgoingErr != nil && assignedErr != nil {
		return PersonalBoard{}, errors.Join(outgoingErr, assignedErr)
	}
	snapshot := PersonalBoard{ReleasesEnabled: r.releaseHistory, Outgoing: outgoing, Assigned: assigned, Linked: []PersonalPR{}}
	r.mu.Lock()
	snapshot.TicketMatchNotice = r.prTicketNotice
	r.mu.Unlock()
	if _, supported := r.store.(prTicketStore); supported && !r.releaseHistory && r.personalOutgoing != "" && snapshot.TicketMatchNotice == "" {
		if outgoing.Status == "stale" || assigned.Status == "stale" || outgoing.Status == "error" || assigned.Status == "error" {
			snapshot.TicketMatchNotice = incompletePRListsNotice
		}
	}
	if storage, ok := r.store.(linkedBoardStore); ok {
		if err := r.addLinkedRows(ctx, storage, &snapshot, tracked); err != nil {
			return PersonalBoard{}, err
		}
	}
	return snapshot, nil
}

func (r *SharedReader) addLinkedRows(ctx context.Context, store linkedBoardStore, snapshot *PersonalBoard, tracked []string) error {
	ids := make([]string, 0, min(len(tracked), 128))
	for _, id := range tracked[:min(len(tracked), 128)] {
		if canonical, err := model.ParseArcanumPR(id); err == nil && canonical == id {
			ids = append(ids, id)
		}
	}
	outgoing := map[string]bool{}
	assigned := map[string]bool{}
	for _, item := range snapshot.Outgoing.Items {
		outgoing[item.ID] = true
	}
	for _, item := range snapshot.Assigned.Items {
		assigned[item.ID] = true
	}
	headers := map[string]PersonalPR{}
	for _, list := range []PersonalPRList{snapshot.Outgoing, snapshot.Assigned} {
		for _, row := range list.Items {
			ids = append(ids, row.ID)
			previous := headers[row.ID]
			if previous.ID == "" || row.UpdatedAt != nil && (previous.UpdatedAt == nil || row.UpdatedAt.After(*previous.UpdatedAt)) {
				headers[row.ID] = row
			}
		}
	}
	facts, err := store.BoardPRs(ctx, ids, personalSearchKey(r.personalOutgoing), personalSearchKey(r.personalAssigned))
	if err != nil {
		return err
	}
	// A positive cached lifecycle wins over old rows from active searches.
	filter := func(rows []PersonalPR) []PersonalPR {
		return slices.DeleteFunc(rows, func(row PersonalPR) bool {
			fact := facts[row.ID]
			return fact.Lifecycle == "merged" || fact.Lifecycle == "discarded"
		})
	}
	snapshot.Outgoing.Items = filter(snapshot.Outgoing.Items)
	snapshot.Assigned.Items = filter(snapshot.Assigned.Items)
	for id, fact := range facts {
		if fact.Lifecycle == "merged" && !fact.Active {
			snapshot.HiddenMergedIDs = append(snapshot.HiddenMergedIDs, id)
		}
		if !fact.Active {
			continue
		}
		saved, inOpen := headers[id]
		if inOpen && fact.Lifecycle != "merged" && fact.Lifecycle != "discarded" {
			continue
		}
		linked := PersonalPR{ID: id, Lifecycle: fact.Lifecycle, Summary: fact.Summary, URL: fact.URL, Author: fact.Author,
			Outgoing: outgoing[id] || fact.Outgoing || r.personalLogin != "" && strings.EqualFold(r.personalLogin, fact.Author), Assigned: assigned[id] || fact.Assigned,
			Issues: saved.Issues, Reviewers: saved.Reviewers, UpdatedAt: saved.UpdatedAt,
		}
		if !fact.UpdatedAt.IsZero() {
			linked.UpdatedAt = &fact.UpdatedAt
		}
		if linked.Summary == "" {
			linked.Summary = saved.Summary
		}
		if linked.URL == "" {
			linked.URL = saved.URL
		}
		if linked.Author == "" {
			linked.Author = saved.Author
		}
		linked.CommonStatus = fact.CommonStatus
		linked.Label = model.PRStatusLabel(linked.Lifecycle, linked.CommonStatus)
		if linked.Label == "" {
			linked.Label = "Status pending"
			if fact.LookupFailed {
				linked.Label = "Status unavailable"
			}
		}
		snapshot.Linked = append(snapshot.Linked, linked)
	}
	slices.Sort(snapshot.HiddenMergedIDs)
	slices.SortFunc(snapshot.Linked, func(a, b PersonalPR) int {
		var aTime, bTime time.Time
		if a.UpdatedAt != nil {
			aTime = *a.UpdatedAt
		}
		if b.UpdatedAt != nil {
			bTime = *b.UpdatedAt
		}
		if order := bTime.Compare(aTime); order != 0 {
			return order
		}
		if order := cmp.Compare(len(a.ID), len(b.ID)); order != 0 {
			return order
		}
		return strings.Compare(a.ID, b.ID)
	})
	return nil
}

func (r *SharedReader) ReleaseBoardPRs(ctx context.Context, includeDone bool) (map[string]model.BoardPRInfo, error) {
	outgoing := ""
	if r.releaseHistory && r.personalLogin != "" {
		outgoing = personalSearchKey(outgoingQuery(r.personalLogin))
	}
	return r.releaseBoardPRs(ctx, outgoing, includeDone)
}

func (r *SharedReader) releaseBoardPRs(ctx context.Context, outgoing string, includeDone bool) (map[string]model.BoardPRInfo, error) {
	store, ok := r.store.(interface {
		ReleaseBoardPRs(context.Context, string, string, bool) (map[string]model.BoardPRInfo, error)
	})
	if !ok {
		return nil, nil
	}
	return store.ReleaseBoardPRs(ctx, outgoing, personalSearchKey(r.personalAssigned), includeDone)
}
