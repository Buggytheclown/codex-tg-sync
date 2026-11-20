package arcanumreview

import (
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
	ID           string             `json:"id"`
	URL          string             `json:"url,omitempty"`
	Summary      string             `json:"summary"`
	Author       string             `json:"author,omitempty"`
	UpdatedAt    time.Time          `json:"updated_at"`
	Issues       []string           `json:"issues,omitempty"`
	Reviewers    []PersonalReviewer `json:"reviewers,omitempty"`
	CommonStatus string             `json:"common_status"`
	Label        string             `json:"label"`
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
	Outgoing PersonalPRList `json:"outgoing"`
	Assigned PersonalPRList `json:"assigned"`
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
		r.personalOutgoing = "open(true);author_or_coauthor(" + login + ")"
		r.personalAssigned = AssignedQuery(login)
	}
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
			Author: item.Author.Name, Issues: item.Issues, UpdatedAt: item.UpdatedAt,
			CommonStatus: item.CommonStatus}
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
	if result.Pages > 1 {
		previous, err := r.loadPersonalSearch(ctx, query)
		if err != nil {
			return err
		}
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
func (r *SharedReader) PersonalBoard(ctx context.Context) (PersonalBoard, error) {
	outgoing, outgoingErr := r.personalList(ctx, r.personalOutgoing)
	assigned, assignedErr := r.personalList(ctx, r.personalAssigned)
	if outgoingErr != nil && assignedErr != nil {
		return PersonalBoard{}, errors.Join(outgoingErr, assignedErr)
	}
	return PersonalBoard{Outgoing: outgoing, Assigned: assigned}, nil
}
