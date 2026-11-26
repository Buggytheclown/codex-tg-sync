package main

import (
	"testing"
	"time"

	"github.com/mideco-tech/codex-tg/internal/arcanumreview"
	"github.com/mideco-tech/codex-tg/internal/model"
	"github.com/mideco-tech/codex-tg/internal/releasewatch"
)

func TestReleaseBoardRetainsGroupUntilLastCheckAndKeepsArchiveContext(t *testing.T) {
	prod := time.Now()
	release := releasewatch.Result{Primary: &model.BoardRelease{Key: "watch:1"}, ProdAt: prod}
	results := map[string]releasewatch.Result{"1": release, "2": release, "3": release, "4": release}
	facts := map[string]model.BoardPRInfo{
		"1": {Outgoing: true, Active: true, ReleaseCheck: true, Lifecycle: "merged"},
		"2": {Outgoing: true, Active: true, ReleaseCheck: true, Lifecycle: "merged"},
		"3": {Outgoing: true, Lifecycle: "merged"},
		"4": {Archived: true, Lifecycle: "merged"},
		"5": {Active: true, Lifecycle: "merged"},
		"6": {Archived: true, Lifecycle: "open"},
	}
	project := func(showDone bool) map[string]arcanumreview.PersonalPR {
		board := arcanumreview.PersonalBoard{
			Linked:   []arcanumreview.PersonalPR{{ID: "2", Lifecycle: "merged"}, {ID: "5", Lifecycle: "merged"}},
			Outgoing: arcanumreview.PersonalPRList{Items: []arcanumreview.PersonalPR{{ID: "6", Summary: "actual header"}}},
		}
		applyBoardReleases(&board, facts, results, showDone)
		got := make(map[string]arcanumreview.PersonalPR)
		for _, pr := range board.Linked {
			got[pr.ID] = pr
		}
		return got
	}
	got := project(false)
	if len(got) != 4 || got["3"].ID != "3" || got["3"].ReleaseInactive || got["5"].Release != nil {
		t.Fatal(got)
	}
	facts["1"] = model.BoardPRInfo{Outgoing: true, Archived: true, Lifecycle: "merged"}
	got = project(true)
	if got["1"].ReleaseInactive || got["3"].ID != "3" || got["6"].ID != "" {
		t.Fatal(got)
	}
	facts["2"] = model.BoardPRInfo{Outgoing: true, Active: true, Archived: true, Lifecycle: "merged"}
	got = project(false)
	if len(got) != 2 || !got["2"].ReleaseInactive {
		t.Fatal(got)
	}
	got = project(true)
	if got["1"].Release == nil || !got["1"].ReleaseInactive || got["3"].ID != "" || got["6"].ID != "" {
		t.Fatal(got)
	}
}
