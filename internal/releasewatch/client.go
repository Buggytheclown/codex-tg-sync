// Package releasewatch reads release facts from the CD MCP server.
package releasewatch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

type Process struct {
	Name        string   `json:"name"`
	TimelineURL string   `json:"timeline_url,omitempty"`
	ConfigPath  string   `json:"config_path"`
	ID          string   `json:"release_id"`
	Stage       string   `json:"prod_stage"`
	Jobs        []string `json:"prod_jobs"`
}

func (p Process) key() string { return p.ConfigPath + ":" + p.ID }

func ParseConfig(raw string) ([]Process, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var processes []Process
	if err := json.Unmarshal([]byte(raw), &processes); err != nil {
		return nil, fmt.Errorf("invalid release processes JSON: %w", err)
	}
	seen := map[string]bool{}
	for _, p := range processes {
		if strings.TrimSpace(p.Name) == "" || !strings.HasSuffix(p.ConfigPath, "a.yaml") ||
			strings.HasPrefix(p.ConfigPath, "/") || path.Clean(p.ConfigPath) != p.ConfigPath ||
			strings.HasPrefix(p.ConfigPath, "../") || strings.Contains(p.ConfigPath, ":") ||
			p.ID == "" || strings.Contains(p.ID, ":") || p.Stage == "" || len(p.Jobs) == 0 || seen[p.key()] {
			return nil, errors.New("each release process needs a unique config path and ID, name, prod stage and prod jobs")
		}
		seen[p.key()] = true
		if p.TimelineURL != "" && !p.validTimeline() {
			return nil, fmt.Errorf("release process %q needs an Arcanum timeline URL for its config path and release ID", p.Name)
		}
		for _, job := range p.Jobs {
			if strings.TrimSpace(job) == "" {
				return nil, errors.New("prod job ID cannot be empty")
			}
		}
	}
	return processes, nil
}

type client interface {
	list(context.Context, Process, int) (releasePage, error)
	free(context.Context, Process, freeCursor) (freePage, error)
	changelog(context.Context, Process, int) ([]change, error)
	detail(context.Context, Process, int) (detail, error)
}

// ReadEvent records one phase of a physical CD CLI invocation.
type ReadEvent struct {
	Phase     string
	Method    string
	Process   string
	StartedAt time.Time
	Duration  time.Duration
	Success   bool
}

type cli struct {
	ya      string
	observe func(ReadEvent)
}

type commit struct {
	Revision int64  `json:"revision"`
	Hash     string `json:"hash"`
}
type change struct {
	Commit commit `json:"commit"`
}
type releasePage struct {
	Releases []launch `json:"releases"`
	More     bool     `json:"has_more"`
	Cursor   int      `json:"next_cursor"`
}
type freeCursor struct {
	Branch string `json:"branch"`
	Number int64  `json:"number"`
}
type freePage struct {
	Commits []change    `json:"commits"`
	Next    *freeCursor `json:"next"`
}
type launchStage struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}
type launch struct {
	Number  int           `json:"launch_number"`
	Version string        `json:"version"`
	Status  string        `json:"status"`
	URL     string        `json:"release_url"`
	Stages  []launchStage `json:"stages"`
	Start   struct {
		Commit commit `json:"commit"`
	} `json:"start_info"`
	Displacement struct {
		Displaced bool `json:"displaced"`
	} `json:"displacement_info"`
}

type stage struct {
	ID       string    `json:"stage_id"`
	Status   string    `json:"status"`
	Finished time.Time `json:"finished"`
}
type job struct {
	ID     string `json:"job_id"`
	Status string `json:"status"`
}
type detail struct {
	Number     int    `json:"launch_number"`
	ConfigPath string `json:"config_path"`
	Process    struct {
		ID string `json:"id"`
	} `json:"process_id"`
	Status string  `json:"status"`
	Stages []stage `json:"stages"`
	Jobs   []job   `json:"jobs"`
}

func (d detail) completeProductionFacts(p Process, listed []launchStage) bool {
	for _, stage := range d.Stages {
		if stage.ID != p.Stage {
			continue
		}
		if stage.Status != "RELEASED" {
			return stage.Status != ""
		}
		if stage.Finished.IsZero() {
			return false
		}
		for _, required := range p.Jobs {
			if !slices.ContainsFunc(d.Jobs, func(job job) bool {
				if job.ID != required {
					return false
				}
				switch job.Status {
				case "SUCCESSFUL", "FAILED", "CANCELED", "CANCELLED", "SKIPPED":
					return true
				default:
					return false
				}
			}) {
				return false
			}
		}
		return true
	}
	return d.Stages != nil && listed != nil && !slices.ContainsFunc(listed, func(stage launchStage) bool { return stage.ID == p.Stage })
}

func (d detail) prodAt(p Process) time.Time {
	for _, required := range p.Jobs {
		ok := false
		for _, job := range d.Jobs {
			if job.ID == required && job.Status == "SUCCESSFUL" {
				ok = true
				break
			}
		}
		if !ok {
			return time.Time{}
		}
	}
	for _, stage := range d.Stages {
		if stage.ID == p.Stage && stage.Status == "RELEASED" {
			return stage.Finished
		}
	}
	return time.Time{}
}

func (c cli) call(ctx context.Context, out any, process Process, tool string, pairs ...string) (err error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	args := []string{"tool", "mcp", "connect", "cd", "--no-browser", "--raw", "--tool", tool}
	for _, pair := range pairs {
		args = append(args, "--arg", pair)
	}
	if c.observe != nil {
		started := time.Now()
		event := ReadEvent{Phase: "start", Method: tool, Process: process.Name, StartedAt: started.UTC()}
		c.observe(event)
		defer func() {
			event.Phase = "finish"
			event.Duration = time.Since(started)
			event.Success = err == nil
			c.observe(event)
		}()
	}
	data, err := exec.CommandContext(ctx, c.ya, args...).Output()
	if err != nil {
		return fmt.Errorf("CD %s command failed: %w", tool, err)
	}
	var reply struct {
		Error  json.RawMessage `json:"error"`
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal(data, &reply); err != nil {
		return fmt.Errorf("CD %s response is not JSON", tool)
	}
	if len(reply.Error) > 0 || reply.Result.IsError || len(reply.Result.Content) != 1 ||
		strings.TrimSpace(reply.Result.Content[0].Text) == "null" {
		return fmt.Errorf("CD %s returned an error or no data", tool)
	}
	if err := json.Unmarshal([]byte(reply.Result.Content[0].Text), out); err != nil {
		return fmt.Errorf("CD %s response has an unexpected shape: %w", tool, err)
	}
	return nil
}

func (c cli) list(ctx context.Context, p Process, cursor int) (releasePage, error) {
	args := []string{"config_path:" + p.ConfigPath, "release_id:" + p.ID, "branch:trunk", "limit:10"}
	if cursor != 0 {
		args = append(args, "cursor:"+strconv.Itoa(cursor))
	}
	var page releasePage
	err := c.call(ctx, &page, p, "list_releases", args...)
	return page, err
}
func (c cli) free(ctx context.Context, p Process, cursor freeCursor) (freePage, error) {
	args := []string{"config_path:" + p.ConfigPath, "release_id:" + p.ID}
	if cursor.Branch != "" {
		args = append(args, "offset_branch:"+cursor.Branch, "offset_number:"+strconv.FormatInt(cursor.Number, 10))
	}
	var page freePage
	err := c.call(ctx, &page, p, "get_free_commits", args...)
	return page, err
}
func (c cli) changelog(ctx context.Context, p Process, number int) ([]change, error) {
	var changes []change
	err := c.call(ctx, &changes, p, "get_release_changelog", "configPath:"+p.ConfigPath, "releaseId:"+p.ID, "launchNumber:"+strconv.Itoa(number))
	return changes, err
}
func (c cli) detail(ctx context.Context, p Process, number int) (detail, error) {
	var d detail
	err := c.call(ctx, &d, p, "get_release_launch", "config_path:"+p.ConfigPath, "release_id:"+p.ID, "launch_number:"+strconv.Itoa(number))
	if err == nil && (number != d.Number || p.ConfigPath != d.ConfigPath || p.ID != d.Process.ID || d.Status == "") {
		err = errors.New("CD returned an unexpected release launch")
	}
	return d, err
}

func releaseURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || (u.Host != "a.yandex-team.ru" && u.Host != "arcanum.yandex-team.ru") {
		return ""
	}
	return raw
}

func (p Process) validTimeline() bool {
	if releaseURL(p.TimelineURL) == "" {
		return false
	}
	u, _ := url.Parse(p.TimelineURL)
	parts := strings.Split(u.Path, "/")
	query := u.Query()
	dir := path.Dir(p.ConfigPath)
	if dir == "." {
		dir = ""
	}
	return len(parts) == 6 && parts[1] == "services" && parts[2] != "" &&
		parts[3] == "ci" && parts[4] == "releases" && parts[5] == "timeline" &&
		query.Get("dir") == dir && query.Get("id") == p.ID &&
		!query.Has("version") && !query.Has("number") && u.Fragment == ""
}

func (p Process) boardURL(launchURL, version string) string {
	if safe := releaseURL(launchURL); safe != "" {
		return safe
	}
	if p.TimelineURL == "" || version == "" {
		return p.TimelineURL
	}
	u, _ := url.Parse(p.TimelineURL)
	u.Path = strings.TrimSuffix(u.Path, "/timeline") + "/flow"
	u.RawPath = ""
	query := u.Query()
	query.Set("version", version)
	u.RawQuery = query.Encode()
	return u.String()
}
