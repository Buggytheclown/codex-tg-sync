package arcanumreview

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"
)

const searchItemFields = "id,url,summary,author(uid,name),status,full_status,common_status,active_diff_set(id,arc_branch_heads(from_id)),diff_sets(id,status,published_at)"
const SearchFields = "review_requests(" + searchItemFields + "),total_count"
const personalSearchFields = "review_requests(" + searchItemFields + ",merge_commit,closed_at,updated_at,issues,reviewers(user(name),review_system(display_name),action)),total_count"

type SearchItem struct {
	ID          int64      `json:"id"`
	URL         string     `json:"url"`
	Summary     string     `json:"summary"`
	Author      PRIdentity `json:"author"`
	MergeCommit string     `json:"merge_commit"`
	ClosedAt    time.Time  `json:"closed_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	Issues      []string   `json:"issues"`
	Reviewers   []struct {
		User struct {
			Name string `json:"name"`
		} `json:"user"`
		System struct {
			Name string `json:"display_name"`
		} `json:"review_system"`
		Action string `json:"action"`
	} `json:"reviewers"`
	Status       string `json:"status"`
	Lifecycle    string `json:"full_status"`
	CommonStatus string `json:"common_status"`
	Active       struct {
		ID    int64 `json:"id"`
		Heads struct {
			FromID string `json:"from_id"`
		} `json:"arc_branch_heads"`
	} `json:"active_diff_set"`
	Diffs []struct {
		ID          int64  `json:"id"`
		Status      string `json:"status"`
		PublishedAt string `json:"published_at"`
	} `json:"diff_sets"`
	Snapshot PRSnapshot `json:"-"`
}
type SearchResult struct {
	Items    []SearchItem
	Complete bool
	Pages    int
}

func (p SearchItem) activePublished() (published, known bool) {
	for _, diff := range p.Diffs {
		if diff.ID == p.Active.ID && p.Active.ID != 0 {
			return diff.Status == "published", diff.Status != ""
		}
	}
	return false, p.Active.ID == 0 && p.Status == "draft"
}

func (p SearchItem) snapshot() PRSnapshot {
	s := PRSnapshot{MergeCommit: p.MergeCommit, RevisionKnown: p.Diffs != nil, ID: p.ID, Author: p.Author, Status: p.Lifecycle, CommonStatus: p.CommonStatus}
	// Arcanum maps these full statuses to pending_review. Keep the phase
	// separately so readers can display it without treating it as a merge.
	switch p.Lifecycle {
	case "uploading", "errors", "configuration_failed", "conflicts", "no_changes", "merging", "merge_failed":
		s.Status = "open"
		if s.CommonStatus == "" {
			s.CommonStatus = p.Lifecycle
		}
	}
	if p.CommonStatus == "merged" && (s.Status == "" || s.Status == "merged") {
		s.Status = "merged"
	}
	if s.Status == "merged" {
		if p.CommonStatus != "" && p.CommonStatus != "merged" {
			s.Status = ""
		}
		return s
	}
	if s.Status != "open" && s.Status != "discarded" {
		s.Status = ""
	}
	if p.CommonStatus == "merged" {
		s.Status = ""
	}
	var latest time.Time
	for _, d := range p.Diffs {
		if d.Status != "published" {
			continue
		}
		if d.ID == p.Active.ID {
			s.PublishedDiffID = d.ID
			s.HeadCommit = p.Active.Heads.FromID
			return s
		}
		at, err := time.Parse(time.RFC3339Nano, d.PublishedAt)
		if err == nil && at.After(latest) {
			s.PublishedDiffID = d.ID
			latest = at
		}
	}
	return s
}

// Search retains positive rows on a later page failure. Complete is required
// for discovery; absence is never a lifecycle observation. wanted permits
// author lookups to stop as soon as all currently needed IDs have been found.
func (c *CLIClient) Search(ctx context.Context, query string, limit int, wanted map[int64]bool) (SearchResult, error) {
	return c.searchWithFields(ctx, query, limit, wanted, SearchFields)
}

func (c *CLIClient) searchWithFields(ctx context.Context, query string, limit int, wanted map[int64]bool, fields string) (SearchResult, error) {
	return c.searchSince(ctx, query, limit, wanted, fields, time.Time{})
}

type searchPage struct {
	Items []SearchItem `json:"review_requests"`
	Total *int         `json:"total_count"`
	Next  *bool        `json:"has_next"`
}

func (c *CLIClient) readSearchPage(ctx context.Context, query string, limit, offset int, fields string) (searchPage, error) {
	var page searchPage
	err := c.readJSON(ctx, &page, "pr", "search", "--query", query, "--limit", strconv.Itoa(limit), "--offset", strconv.Itoa(offset), "--order=-updated_at", "--fields", fields)
	if err != nil {
		return page, fmt.Errorf("PR search offset=%d: %w", offset, err)
	}
	if page.Items == nil {
		return page, errors.New("PR search page unavailable")
	}
	if len(page.Items) > limit {
		return page, errors.New("PR search page exceeds limit")
	}
	return page, nil
}

func (p searchPage) complete(limit, offset, total int) (bool, error) {
	switch {
	case total >= 0:
		if offset+len(p.Items) > total {
			return false, errors.New("PR search count exceeded")
		}
		if offset+len(p.Items) == total {
			return true, nil
		}
	case p.Next == nil || !*p.Next:
		return len(p.Items) < limit, nil
	}
	if len(p.Items) != limit {
		return false, errors.New("PR search short intermediate page")
	}
	return false, nil
}

func (c *CLIClient) searchSince(ctx context.Context, query string, limit int, wanted map[int64]bool, fields string, since time.Time) (SearchResult, error) {
	result := SearchResult{}
	if limit <= 0 {
		limit = 100
	}
	if fields != personalSearchFields {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, cliTimeout)
		defer cancel()
	}
	seen := map[int64]bool{}
	var lastUpdated time.Time
	found := map[int64]bool{}
	total := -1
	for offset := 0; ; offset += limit {
		page, err := c.readSearchPage(ctx, query, limit, offset, fields)
		if err != nil {
			return result, err
		}
		result.Pages++
		if page.Total != nil {
			if *page.Total < 0 || (total >= 0 && total != *page.Total) {
				return result, errors.New("PR search count changed")
			}
			total = *page.Total
		}
		for _, p := range page.Items {
			if p.ID <= 0 || seen[p.ID] {
				return result, errors.New("PR search repeated or invalid row")
			}
			if !since.IsZero() && (p.UpdatedAt.IsZero() || !lastUpdated.IsZero() && p.UpdatedAt.After(lastUpdated)) {
				return result, errors.New("PR history has invalid update order")
			}
			lastUpdated = p.UpdatedAt
			seen[p.ID] = true
			p.Snapshot = p.snapshot()
			result.Items = append(result.Items, p)
			found[p.ID] = true
		}
		if total >= 0 && offset+len(page.Items) > total {
			return result, errors.New("PR search count exceeded")
		}
		if len(wanted) > 0 {
			all := true
			for id := range wanted {
				all = all && found[id]
			}
			if all {
				return result, nil
			}
		}
		complete, err := page.complete(limit, offset, total)
		if err != nil || complete {
			result.Complete = complete
			return result, err
		}
		if !since.IsZero() && len(page.Items) > 0 && page.Items[len(page.Items)-1].UpdatedAt.Before(since) {
			result.Complete = true
			return result, nil
		}
	}
}

func (c *CLIClient) ReadPRInfo(ctx context.Context, id int64) (PRSnapshot, error) {
	var value struct {
		MergeCommit string          `json:"merge_commit"`
		ID          int64           `json:"id"`
		Status      string          `json:"status"`
		Author      json.RawMessage `json:"author"`
		Summary     json.RawMessage `json:"summary"`
		URL         json.RawMessage `json:"url"`
		UpdatedAt   json.RawMessage `json:"updated_at"`
	}
	err := c.readJSON(ctx, &value, "pr", "get", strconv.FormatInt(id, 10), "--fields", "id,status,author(uid,name),summary,url,updated_at,merge_commit")
	if err != nil {
		return PRSnapshot{}, err
	}
	if value.ID != id || (value.Status != "open" && value.Status != "merged" && value.Status != "discarded") {
		return PRSnapshot{}, errors.New("incomplete PR lifecycle")
	}
	s := PRSnapshot{ID: value.ID, Status: value.Status, MergeCommit: value.MergeCommit}
	var author PRIdentity
	if json.Unmarshal(value.Author, &author) == nil {
		s.Author = author
	}
	_ = json.Unmarshal(value.Summary, &s.Summary)
	_ = json.Unmarshal(value.URL, &s.URL)
	_ = json.Unmarshal(value.UpdatedAt, &s.UpdatedAt)
	return s, nil
}

func (c *CLIClient) ReadPRComments(ctx context.Context, id int64) ([]PRComment, error) {
	var comments []PRComment
	err := c.readJSON(ctx, &comments, "pr", "comments", strconv.FormatInt(id, 10), "--with-dropped", "--fields", "id,issue_status,is_draft,author(uid,name),reply_to_id,deleted_at,created_at,status_updated_at,status_updated_by(uid,name)")
	if err == nil && comments == nil {
		err = errors.New("PR comments unavailable")
	}
	return comments, err
}
