package polling

import (
	"encoding/json"
	"github.com/mideco-tech/codex-tg/internal/arcanumreview"
	"testing"
)

func published(id int64, author string, reply int64, status string) arcanumreview.PRComment {
	draft := false
	return arcanumreview.PRComment{ID: id, Author: arcanumreview.PRIdentity{Name: author}, ReplyToID: reply, IssueStatus: status, IsDraft: &draft}
}
func TestPRWaitAnyKeepsAcceptedHeadWhileTrackingNewReviewComments(t *testing.T) {
	cfg := Config{Login: "reviewer", Conditions: []string{ConditionCommit, ConditionAnswered}}
	old := PRCursor{HeadCommit: "old", CommonStatus: "waiting_for_review"}
	now := arcanumreview.PRSnapshot{HeadCommit: "new", CommonStatus: "waiting_for_review", Comments: []arcanumreview.PRComment{published(1, "reviewer", 0, "open"), published(2, "author", 1, "")}}
	next, reasons := ComparePR(cfg, old, now, 2)
	if len(reasons) != 2 || next.HeadCommit != "new" {
		t.Fatalf("reasons %v cursor %#v", reasons, next)
	}
	_, again := ComparePR(cfg, next, now, 3)
	if len(again) != 0 {
		t.Fatalf("consumed event retriggered: %v", again)
	}
}
func TestPRWaitNoVacuousOrSelfDraftReply(t *testing.T) {
	cfg := Config{Login: "reviewer", Conditions: []string{ConditionAnswered}}
	old := PRCursor{HeadCommit: "a", Generation: 1}
	if _, r := ComparePR(cfg, old, arcanumreview.PRSnapshot{}, 1); len(r) > 0 {
		t.Fatal(r)
	}
	comments := []arcanumreview.PRComment{published(1, "reviewer", 0, "open"), published(2, "reviewer", 1, ""), published(3, "author", 2, "")}
	comments[2].IsDraft = nil
	if _, r := ComparePR(cfg, old, arcanumreview.PRSnapshot{Comments: comments}, 2); len(r) > 0 {
		t.Fatal(r)
	}
	comments[2] = published(3, "author", 2, "")
	if _, r := ComparePR(cfg, old, arcanumreview.PRSnapshot{Comments: comments}, 2); len(r) != 1 {
		t.Fatalf("nested reply not recognized %v", r)
	}
}
func TestPRWaitAllResolvedAndStatusEdges(t *testing.T) {
	cfg := Config{Conditions: []string{ConditionResolved, ConditionChanges}}
	old := PRCursor{Generation: 1, CommonStatus: "waiting_for_review", Tracked: []int64{1, 2}}
	snap := arcanumreview.PRSnapshot{CommonStatus: "waiting_for_review", Comments: []arcanumreview.PRComment{published(1, "r", 0, "resolved"), published(2, "r", 0, "open")}}
	next, r := ComparePR(cfg, old, snap, 1)
	if len(r) > 0 {
		t.Fatal(r)
	}
	snap.Comments[1].IssueStatus = "resolved"
	snap.CommonStatus = "waiting_for_changes"
	next, r = ComparePR(cfg, next, snap, 1)
	if len(r) != 2 {
		t.Fatalf("expected two ANY reasons %v", r)
	}
	if _, r = ComparePR(cfg, next, snap, 2); len(r) > 0 {
		t.Fatalf("unchanged status repeated %v", r)
	}
}
func TestPRWaitFirstObservationSeedsCommitAndRequestChanges(t *testing.T) {
	cfg := Config{Conditions: []string{ConditionCommit, ConditionChanges, ConditionResolved}}
	_, r := ComparePR(cfg, PRCursor{}, arcanumreview.PRSnapshot{HeadCommit: "a", CommonStatus: "waiting_for_changes"}, 1)
	if len(r) > 0 {
		t.Fatalf("first observation isn't an edge %v", r)
	}
}

func TestPRWaitRetainsHeadAcrossDraftAndFindsIssueResolvedBeforeRearm(t *testing.T) {
	issue := published(1, "reviewer", 0, "resolved")
	issue.CreatedAt = "2026-10-06T10:01:00Z"
	old := PRCursor{HeadCommit: "accepted", Since: "2026-10-06T10:00:00Z"}
	next, reasons := ComparePR(Config{Conditions: []string{ConditionResolved}}, old, arcanumreview.PRSnapshot{Comments: []arcanumreview.PRComment{issue}}, 2)
	if len(reasons) != 1 || next.HeadCommit != "accepted" {
		t.Fatalf("cursor %#v reasons %v", next, reasons)
	}
	old.Since = "2026-10-06T11:00:00Z"
	if _, reasons = ComparePR(Config{Conditions: []string{ConditionResolved}}, old, arcanumreview.PRSnapshot{Comments: []arcanumreview.PRComment{issue}}, 2); len(reasons) > 0 {
		t.Fatal("historical resolved issue retriggered")
	}
}

func TestMergeFailuresTrackObservedEdgesAndPublishedRevision(t *testing.T) {
	cfg := Config{Conditions: []string{ConditionMergeChecks}}
	snap := arcanumreview.PRSnapshot{PublishedDiffID: 9, Checks: []arcanumreview.PRCheck{{Key: arcanumreview.CheckKey{System: "ci", Type: "tests"}, Required: true, Status: "failure"}}}
	next, reasons := ComparePR(cfg, PRCursor{}, snap, 1)
	if len(reasons) != 1 || reasons[0] != ConditionMergeChecks {
		t.Fatal(reasons)
	}
	raw := jsonBytes(next)
	var restored PRCursor
	if err := json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	next, reasons = ComparePR(cfg, restored, snap, 2)
	if len(reasons) != 0 {
		t.Fatal("rearm repeated failure", reasons)
	}
	snap.Checks[0].Status = "pending"
	next, reasons = ComparePR(cfg, next, snap, 2)
	if len(reasons) != 0 {
		t.Fatal(reasons)
	}
	snap.Checks[0].Status = "failure"
	next, reasons = ComparePR(cfg, next, snap, 2)
	if len(reasons) != 1 {
		t.Fatal("observed retry missed", reasons)
	}
	snap.PublishedDiffID = 10
	next, reasons = ComparePR(cfg, next, snap, 3)
	if len(reasons) != 1 {
		t.Fatal("new revision missed", reasons)
	}
	snap.Checks = append(snap.Checks, arcanumreview.PRCheck{Key: arcanumreview.CheckKey{System: "CI", Type: "lint"}, Required: true, Status: "failure"})
	_, reasons = ComparePR(cfg, next, snap, 4)
	if len(reasons) != 1 {
		t.Fatal("new failed check missed", reasons)
	}
}
func TestUnreadChecksNeverClearAcceptedFailure(t *testing.T) {
	old := PRCursor{ChecksDiffID: 9, FailedChecks: []arcanumreview.CheckKey{{System: "ci", Type: "tests"}}}
	next, reasons := ComparePR(Config{Conditions: []string{ConditionMergeChecks}}, old, arcanumreview.PRSnapshot{PublishedDiffID: 9}, 1)
	if len(reasons) != 0 || len(next.FailedChecks) != 1 {
		t.Fatalf("%#v %v", next, reasons)
	}
}

func TestAllMyCommentsAnsweredDuringActiveWait(t *testing.T) {
	cfg := Config{Login: "reviewer", ConditionGroups: [][]string{{ConditionCommit, ConditionAnswered}}}
	old := PRCursor{Generation: 4, HeadCommit: "previous", ConsumedReplies: []int64{2}}
	snap := arcanumreview.PRSnapshot{HeadCommit: "updated", Comments: []arcanumreview.PRComment{
		published(1, "reviewer", 0, "resolved"), published(2, "author", 1, ""),
		published(3, "peer", 0, "open"), published(4, "reviewer", 0, ""),
		published(5, "reviewer", 3, ""), published(6, "author", 3, ""),
		published(7, "reviewer", 0, "open"), published(8, "author", 7, ""),
	}}
	snap.Comments[4].CreatedAt = "2026-10-06T11:01:00Z"
	snap.Comments[5].CreatedAt = "2026-10-06T11:00:00Z"
	check := func(want bool) {
		t.Helper()
		var reasons []string
		old, reasons = ComparePR(cfg, old, snap, 4)
		if (len(reasons) == 2) != want || (!want && len(reasons) != 0) {
			t.Fatalf("reasons %v, want both conditions = %v", reasons, want)
		}
	}
	check(false)
	snap.Comments = append(snap.Comments, published(9, "author", 4, ""), published(10, "reviewer", 0, ""))
	check(false) // The peer's thread still needs a reply after our follow-up.
	snap.Comments[5].CreatedAt = "2026-10-06T11:02:00Z"
	check(false) // Our plain comment added during this wait still needs an answer.
	snap.Comments = append(snap.Comments, published(11, "author", 10, ""))
	check(true)
	check(false)
	snap.HeadCommit = "next"
	check(true) // Earlier replies still count towards the AND condition.
}

func TestAllMyCommentsAnsweredOncePerNewReply(t *testing.T) {
	cfg := Config{Login: "reviewer", ConditionGroups: [][]string{{ConditionAnswered}}}
	snap := arcanumreview.PRSnapshot{Comments: []arcanumreview.PRComment{
		published(1, "reviewer", 0, ""), published(2, "author", 1, ""),
		published(3, "reviewer", 0, ""), published(4, "author", 3, ""),
	}}
	deleted := published(5, "reviewer", 0, "")
	deleted.DeletedAt = "2026-10-06T11:00:00Z"
	snap.Comments = append(snap.Comments, deleted)
	old := PRCursor{Generation: 1, ConsumedReplies: []int64{2, 4}}
	if _, reasons := ComparePR(cfg, old, snap, 2); len(reasons) != 0 {
		t.Fatalf("replayed old replies: %v", reasons)
	}
	snap.Comments = append(snap.Comments, published(6, "author", 3, ""))
	next, reasons := ComparePR(cfg, old, snap, 2)
	if len(reasons) != 1 {
		t.Fatalf("missed new reply: %v", reasons)
	}
	if _, reasons = ComparePR(cfg, next, snap, 3); len(reasons) != 0 {
		t.Fatalf("replayed accepted reply: %v", reasons)
	}
}

func TestAnsweredChecksOnlyFreshCommentCoverage(t *testing.T) {
	cfg := Config{Login: "reviewer", Conditions: []string{ConditionCommit, ConditionAnswered}}
	old := PRCursor{HeadCommit: "previous", Generation: 1}
	snap := arcanumreview.PRSnapshot{HeadCommit: "previous", Comments: []arcanumreview.PRComment{
		published(1, "reviewer", 0, ""), published(2, "author", 1, ""),
	}, Coverage: &arcanumreview.Coverage{Comments: true, Groups: map[string]bool{groupKey([]string{ConditionCommit}): true}}}
	next, reasons := ComparePR(cfg, old, snap, 1)
	if len(reasons) != 0 || len(next.ConsumedReplies) != 0 {
		t.Fatalf("stale comments caused an event: %v", reasons)
	}
	snap.Coverage.Groups[groupKey([]string{ConditionAnswered})] = true
	next, reasons = ComparePR(cfg, next, snap, 1)
	if len(reasons) != 1 || reasons[0] != ConditionAnswered {
		t.Fatalf("fresh answer missed: %v", reasons)
	}
	cfg = Config{Login: "reviewer", ConditionGroups: [][]string{{ConditionAnswered, ConditionAnswered}}}
	snap.Coverage = nil
	if _, reasons = ComparePR(cfg, next, snap, 2); len(reasons) != 0 {
		t.Fatalf("duplicate answer terms replayed consumed replies: %v", reasons)
	}
}
