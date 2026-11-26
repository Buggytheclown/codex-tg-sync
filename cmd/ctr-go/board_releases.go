package main

import (
	"slices"
	"strings"

	"github.com/mideco-tech/codex-tg/internal/arcanumreview"
	"github.com/mideco-tech/codex-tg/internal/model"
	"github.com/mideco-tech/codex-tg/internal/releasewatch"
)

func applyBoardReleases(board *arcanumreview.PersonalBoard, facts map[string]model.BoardPRInfo, results map[string]releasewatch.Result, includeDone bool) {
	keep := make(map[string]bool)
	for id, fact := range facts {
		result := results[id]
		if result.Primary != nil && (fact.Active || fact.Outgoing) && !result.PendingProd &&
			(result.ProdAt.IsZero() || fact.ReleaseCheck) {
			keep[result.Primary.Key] = true
		}
	}
	linked := make(map[string]arcanumreview.PersonalPR)
	for _, pr := range board.Linked {
		linked[pr.ID] = pr
	}
	open := make(map[string]bool)
	for _, list := range []arcanumreview.PersonalPRList{board.Outgoing, board.Assigned} {
		for _, row := range list.Items {
			open[row.ID] = true
		}
	}
	for id, fact := range facts {
		if open[id] {
			continue
		}
		result := results[id]
		visible := result.Primary != nil && keep[result.Primary.Key] && (fact.Active || fact.Outgoing)
		if _, exists := linked[id]; !exists && !visible && !(includeDone && fact.Archived) {
			continue
		}
		pr := linked[id]
		if pr.ID == "" {
			pr = arcanumreview.PersonalPR{ID: id, URL: fact.URL, Summary: fact.Summary, Author: fact.Author,
				Lifecycle: fact.Lifecycle, CommonStatus: fact.CommonStatus, Outgoing: fact.Outgoing, Assigned: fact.Assigned,
				Label: model.PRStatusLabel(fact.Lifecycle, fact.CommonStatus)}
			if !fact.UpdatedAt.IsZero() {
				pr.UpdatedAt = &fact.UpdatedAt
			}
		}
		if result.Primary != nil {
			pr.Release, pr.OtherReleases, pr.ReleaseError = result.Primary, result.Other, result.Error
			pr.ReleaseInactive = !visible
		}
		linked[id] = pr
	}
	board.Linked = board.Linked[:0]
	for _, pr := range linked {
		board.Linked = append(board.Linked, pr)
	}
	slices.SortFunc(board.Linked, func(a, b arcanumreview.PersonalPR) int {
		if a.UpdatedAt != nil && b.UpdatedAt != nil {
			if order := b.UpdatedAt.Compare(*a.UpdatedAt); order != 0 {
				return order
			}
		} else if a.UpdatedAt != nil {
			return -1
		} else if b.UpdatedAt != nil {
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
}
