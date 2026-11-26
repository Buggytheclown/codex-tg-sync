package polling

import (
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/mideco-tech/codex-tg/internal/model"
)

type releaseCursor struct {
	Scope      string    `json:"scope"`
	PR         string    `json:"pr"`
	Generation int64     `json:"generation"`
	ProdAt     time.Time `json:"prod_at"`
}

func (c *Checker) checkRelease(p model.TaskPolling, cfg Config, now time.Time, out model.TaskPollingOutcome) (model.TaskPollingOutcome, error) {
	out.ReleasePR = &p.LinkedPR
	if c.Releases == nil {
		return out, errors.New("no release processes configured")
	}
	out.Waiting = true
	if p.LinkedPR == "" {
		return out, nil
	}
	var saved releaseCursor
	if len(p.Cursor) > 0 {
		if err := json.Unmarshal(p.Cursor, &saved); err != nil {
			return out, err
		}
	}
	result := c.Releases(p.LinkedPR)
	if result.Error != p.LastError && (result.Error != "" || result.Primary != nil) {
		out.DiagnosticNew, out.DiagnosticError, out.ObservationAt = true, result.Error, timestamp(now)
	}
	prod := result.ProdAt
	safe := saved.Scope == c.ReleaseScope && saved.PR == p.LinkedPR && saved.Generation == p.Generation && !saved.ProdAt.IsZero()
	if safe && (prod.IsZero() || saved.ProdAt.Before(prod)) {
		prod = saved.ProdAt
	}
	if prod.IsZero() {
		return out, nil
	}
	delay := time.Duration(*cfg.DelayMinutes) * time.Minute
	due := prod.Add(delay)
	out.NextCheckAt = timestamp(due)
	if !safe || !saved.ProdAt.Equal(prod) {
		out.ReleaseCursor = true
		out.Cursor = jsonBytes(releaseCursor{Scope: c.ReleaseScope, PR: p.LinkedPR, Generation: p.Generation, ProdAt: prod})
	}
	if now.Before(due) {
		return out, nil
	}
	out.Waiting = false
	out.Events = []model.PollingEvent{{
		Key: "release:" + strconv.FormatInt(p.Generation, 10), Title: "Released to production",
		Payload:   jsonBytes(map[string]string{"release_pr_id": p.LinkedPR, "prod_at": string(timestamp(prod))}),
		Variables: map[string]string{"pr_id": p.LinkedPR, "prod_at": string(timestamp(prod))},
	}}
	return out, nil
}
