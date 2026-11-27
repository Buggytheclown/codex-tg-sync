package polling

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/mideco-tech/codex-tg/internal/arcanumreview"
	"github.com/mideco-tech/codex-tg/internal/model"
)

func managedPRSection(task model.Task) bool {
	if task.Polling == nil || !model.PRSectionSource(task.SourceKey, task.Polling.Type) {
		return false
	}
	cfg, err := DecodeConfig(*task.Polling)
	return err == nil && cfg.OnDiscovery != ""
}

func (c *Checker) sectionDiscovery(task model.Task) (model.PRSectionBatch, error) {
	reader, ok := c.pr.(*arcanumreview.SharedReader)
	if !ok {
		return model.PRSectionBatch{}, nil
	}
	rows, observed, err := reader.SectionPRs(task.SourceKey == model.PRFeedbackSourceKey)
	if err != nil || observed.IsZero() {
		return model.PRSectionBatch{}, err
	}
	cfg, err := DecodeConfig(*task.Polling)
	if err != nil {
		return model.PRSectionBatch{}, err
	}
	login := cfg.Login
	if c.Login != nil {
		login = *c.Login
	}
	batch := model.PRSectionBatch{SourceID: task.ID, Generation: task.Polling.Generation, ObservedAt: timestamp(observed), Login: login}
	for _, pr := range rows {
		batch.Candidates = append(batch.Candidates, model.PRSectionCandidate{
			ID: strconv.FormatInt(pr.ID, 10), Title: pr.Summary, Author: pr.Author.Name,
			Head: pr.Snapshot.HeadCommit, Status: pr.Snapshot.CommonStatus,
		})
	}
	return batch, nil
}

type sectionObservation struct {
	generation int64
	at         model.TimeString
}

func (r *Runner) reconcilePRSections(ctx context.Context, tasks []model.Task) error {
	checker, canRead := r.checker.(interface {
		sectionDiscovery(model.Task) (model.PRSectionBatch, error)
	})
	store, canWrite := r.store.(interface {
		AcceptPRSections(context.Context, []model.PRSectionBatch, int64) (int, error)
	})
	if !canRead || !canWrite {
		return nil
	}
	var batches []model.PRSectionBatch
	hasUpdates := false
	var failures []error
	for _, task := range tasks {
		if !managedPRSection(task) {
			continue
		}
		batch, err := checker.sectionDiscovery(task)
		if err != nil {
			if r.status != nil {
				r.status.NoteExternalPollResult(ctx, sourceName(*task.Polling), err)
			}
			failures = append(failures, fmt.Errorf("discover %s: %w", task.Title, err))
			continue
		}
		observed := sectionObservation{batch.Generation, batch.ObservedAt}
		if batch.ObservedAt != "" {
			batches = append(batches, batch)
			hasUpdates = hasUpdates || r.sectionObservations[task.ID] != observed
		}
	}
	if !hasUpdates {
		return errors.Join(failures...)
	}
	_, err := store.AcceptPRSections(ctx, batches, r.topicID)
	for _, batch := range batches {
		if r.status != nil {
			r.status.NoteExternalPollResult(ctx, sourceName(model.TaskPolling{TaskID: batch.SourceID}), err)
		}
		if err == nil {
			r.sectionObservations[batch.SourceID] = sectionObservation{batch.Generation, batch.ObservedAt}
		}
	}
	return errors.Join(append(failures, err)...)
}
