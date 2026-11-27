package polling

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/mideco-tech/codex-tg/internal/arcanumreview"
	"github.com/mideco-tech/codex-tg/internal/model"
	"github.com/mideco-tech/codex-tg/internal/storage"
)

type mergePR struct {
	fakePR
	checks     []arcanumreview.PRCheck
	checkErr   error
	checkReads int
	reads      []int64
	count      int
	common     string
	failAt     int64
	errAt      int64
}

func failedCheck() arcanumreview.PRCheck {
	return arcanumreview.PRCheck{Key: arcanumreview.CheckKey{System: "ci", Type: "tests"}, Required: true, Status: "failure", Description: "Tests failed", URI: "https://example.com/run"}
}
func (f *mergePR) ListAuthoredOpen(context.Context, string) ([]arcanumreview.PullRequest, error) {
	prs := []arcanumreview.PullRequest{}
	for id := int64(1); id <= int64(f.count); id++ {
		prs = append(prs, arcanumreview.PullRequest{ID: id, Author: "alice", Summary: fmt.Sprint("PR ", id)})
	}
	return prs, nil
}
func (f *mergePR) ReadPRSnapshot(_ context.Context, id int64) (arcanumreview.PRSnapshot, error) {
	f.reads = append(f.reads, id)
	common := f.common
	if common == "" {
		common = "waiting_for_review"
	}
	return arcanumreview.PRSnapshot{ID: id, Status: "open", Author: arcanumreview.PRIdentity{Name: "alice"}, CommonStatus: common, PublishedDiffID: id, HeadCommit: "head", Comments: []arcanumreview.PRComment{}}, nil
}
func (f *mergePR) ReadPRChecks(_ context.Context, id int64) ([]arcanumreview.PRCheck, error) {
	f.checkReads++
	if id == f.errAt {
		return nil, errors.New("check page unavailable")
	}
	if f.checkErr != nil {
		return nil, f.checkErr
	}
	if f.failAt > 0 {
		if id == f.failAt {
			return []arcanumreview.PRCheck{failedCheck()}, nil
		}
		return []arcanumreview.PRCheck{}, nil
	}
	return f.checks, nil
}
func feedbackSource() model.TaskPolling {
	return model.TaskPolling{TaskID: "source", Type: TypeChanges, Mode: model.PollingRepeat, Config: jsonBytes(Config{Login: "alice", CheckMergeFailures: true}), Action: model.TaskPollingAction{Type: model.PollingCreateTask, ChildDefinition: &model.TaskDefinition{Title: "Fix {{pr_title}}", Config: model.TaskConfig{InitialPrompt: "Inspect PR checks"}}}}
}
func TestFeedbackScansBeyondHealthyCandidatesAndSeedsChildBaseline(t *testing.T) {
	client := &mergePR{count: 7, failAt: 6}
	p := feedbackSource()
	checker := NewChecker(client)
	first, err := checker.Check(context.Background(), p, time.Now())
	if err != nil || len(first.Events) != 0 || len(client.reads) != 5 {
		t.Fatalf("%#v %v reads=%v", first, err, client.reads)
	}
	p.Cursor = first.Cursor
	second, err := checker.Check(context.Background(), p, time.Now())
	if err != nil || len(second.Events) != 1 || second.Events[0].SourceKey != "arcanum_changes:6" {
		t.Fatalf("%#v %v", second, err)
	}
	var baseline PRCursor
	if err = json.Unmarshal(second.Events[0].Cursor, &baseline); err != nil {
		t.Fatal(err)
	}
	if baseline.ChecksDiffID != 6 || len(baseline.FailedChecks) != 1 {
		t.Fatal(baseline)
	}
	var facts struct {
		Failed []arcanumreview.PRCheck `json:"failed_checks"`
	}
	json.Unmarshal(second.Events[0].Payload, &facts)
	if len(facts.Failed) != 1 || facts.Failed[0].URI == "" {
		t.Fatal(string(second.Events[0].Payload))
	}
	p.Cursor = second.Cursor
	third, err := checker.Check(context.Background(), p, time.Now())
	if err != nil || len(third.Events) != 0 {
		t.Fatalf("duplicate %#v %v", third, err)
	}
}
func TestFeedbackRequestChangesStillTriggersWithGreenChecks(t *testing.T) {
	client := &mergePR{count: 1, common: "waiting_for_changes", checks: []arcanumreview.PRCheck{}}
	out, err := NewChecker(client).Check(context.Background(), feedbackSource(), time.Now())
	if err != nil || len(out.Events) != 1 {
		t.Fatalf("%#v %v", out, err)
	}
}
func TestMergeChecksOptInAndErrorPreserveCursor(t *testing.T) {
	p := model.TaskPolling{TaskID: "wait", Type: TypePRWait, Mode: model.PollingOnce, Generation: 1, Config: jsonBytes(Config{PRID: "1", Conditions: []string{ConditionChanges}}), Action: model.TaskPollingAction{Type: model.PollingReturnTask}, Cursor: jsonBytes(PRCursor{CommonStatus: "waiting_for_review"})}
	client := &mergePR{checks: []arcanumreview.PRCheck{failedCheck()}}
	out, err := NewChecker(client).Check(context.Background(), p, time.Now())
	if err != nil || len(out.Events) != 0 || client.checkReads != 0 {
		t.Fatalf("disabled %#v %v", out, err)
	}
	p.Config = jsonBytes(Config{PRID: "1", Conditions: []string{ConditionMergeChecks}})
	client.checkErr = errors.New("checks unavailable")
	out, err = NewChecker(client).Check(context.Background(), p, time.Now())
	if err == nil || len(out.Events) != 0 || string(out.Cursor) != string(p.Cursor) {
		t.Fatalf("%#v %v", out, err)
	}
	source := feedbackSource()
	source.Cursor = []byte(`{"seen":[2]}`)
	client.count = 1
	out, err = NewChecker(client).Check(context.Background(), source, time.Now())
	if err == nil || len(out.Events) != 0 {
		t.Fatalf("source %#v %v", out, err)
	}
}
func TestMergeFailurePersistsAcrossReopenAndRearmWithoutDuplicateRequest(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state.db")
	store, err := storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	store.SetTaskPollingValidator(Validate)
	p := model.TaskPolling{Type: TypePRWait, Mode: model.PollingOnce, Config: jsonBytes(Config{PRID: "1", Conditions: []string{ConditionMergeChecks}}), Action: model.TaskPollingAction{Type: model.PollingResumeTask}}
	task, err := store.CreateTask(ctx, model.CreateTaskInput{Title: "Fix PR", Column: model.TaskPollingColumn, ThreadID: "chat", Config: model.TaskConfig{ContinuationPrompt: "Inspect PR checks"}, Polling: &p})
	if err != nil {
		t.Fatal(err)
	}
	client := &mergePR{checks: []arcanumreview.PRCheck{failedCheck()}}
	checker := NewChecker(client)
	out, err := checker.Check(ctx, *task.Polling, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := store.AcceptTaskPollingOutcome(ctx, out, 123); err != nil || !ok {
		t.Fatalf("%v %v", ok, err)
	}
	task, err = store.GetTask(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if task.Column != model.TaskInbox || len(task.Requests) != 1 || task.Requests[0].TargetThreadID != "chat" {
		t.Fatalf("%#v", task)
	}
	events, err := store.ListTaskEvents(ctx, task.ID)
	if err != nil || len(events) == 0 {
		t.Fatalf("%v %v", events, err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	store.SetTaskPollingValidator(Validate)
	task, err = store.MoveTask(ctx, task.ID, model.MoveTaskInput{ExpectedVersion: task.Version, Column: model.TaskPollingColumn})
	if err != nil {
		t.Fatal(err)
	}
	out, err = checker.Check(ctx, *task.Polling, time.Now())
	if err != nil || len(out.Events) != 0 {
		t.Fatalf("duplicate %#v %v", out, err)
	}
	if _, err = store.AcceptTaskPollingOutcome(ctx, out, 123); err != nil {
		t.Fatal(err)
	}
	task, err = store.GetTask(ctx, task.ID)
	if err != nil || len(task.Requests) != 1 {
		t.Fatalf("%#v %v", task, err)
	}
	client.checks = []arcanumreview.PRCheck{}
	out, err = checker.Check(ctx, *task.Polling, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.AcceptTaskPollingOutcome(ctx, out, 123); err != nil {
		t.Fatal(err)
	}
	task, _ = store.GetTask(ctx, task.ID)
	client.checks = []arcanumreview.PRCheck{failedCheck()}
	out, err = checker.Check(ctx, *task.Polling, time.Now())
	if err != nil || len(out.Events) != 1 {
		t.Fatalf("retry %#v %v", out, err)
	}
}

func TestMergeCheckConfigRejectsWrongSourceAndMalformedFlag(t *testing.T) {
	p := feedbackSource()
	p.Type = TypeReview
	if err := Validate(p); err == nil {
		t.Fatal("merge check discovery accepted on review source")
	}
	p = feedbackSource()
	p.Config = []byte(`{"login":"alice","check_merge_failures":"true"}`)
	if err := Validate(p); err == nil {
		t.Fatal("malformed flag accepted")
	}
}

func TestFeedbackCheckErrorRejectsPartialPass(t *testing.T) {
	p := feedbackSource()
	p.Cursor = []byte(`{"seen":[7]}`)
	client := &mergePR{count: 2, checks: []arcanumreview.PRCheck{failedCheck()}, errAt: 2}
	store := &runnerStore{due: []model.TaskPolling{p}}
	if err := NewRunner(store, NewChecker(client), 123).PollOnce(context.Background()); err == nil {
		t.Fatal("partial read error not reported")
	}
	if len(store.outcomes) != 1 || store.outcomes[0].Error == "" || len(store.outcomes[0].Events) != 0 || string(store.outcomes[0].Cursor) != string(p.Cursor) {
		t.Fatalf("%#v", store.outcomes)
	}
}

func TestPRSectionDiscardedFeedbackStaysStoppedAcrossReopen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state.db")
	db, err := storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { db.Close() }()
	def := model.TaskDefinition{Title: "{{pr_title}}", Config: model.TaskConfig{InitialPrompt: "Fix {{pr_url}}"}}
	def.Polling = &model.TaskPolling{Type: TypePRWait, Mode: model.PollingOnce,
		Config: json.RawMessage(`{"pr_id":"{{pr_id}}","complete_on_merge":true}`),
		Action: model.TaskPollingAction{Type: model.PollingReturnTask}}
	source, err := db.BootstrapTaskSource(ctx, model.TaskSourceImport{PRSection: true, Key: "arcanum_changes", Title: "Feedback",
		Definition: def, Polling: model.TaskPolling{Type: TypeChanges, Mode: model.PollingRepeat,
			Config: jsonBytes(Config{Login: "alice", CheckMergeFailures: true})}})
	if err != nil {
		t.Fatal(err)
	}
	batch := model.PRSectionBatch{SourceID: source.ID, Generation: source.Polling.Generation, ObservedAt: model.NowString(),
		Candidates: []model.PRSectionCandidate{{ID: "42", Title: "Changed", Author: "alice"}}}
	if n, err := db.AcceptPRSections(ctx, []model.PRSectionBatch{batch}, 123); err != nil || n != 1 {
		t.Fatalf("discovery: %d %v", n, err)
	}
	tasks, err := db.ListTasks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var card model.Task
	for _, task := range tasks {
		if task.SourceTaskID == source.ID {
			card = task
		}
	}
	client := &sectionFeedbackPR{}
	check := func(status string) model.TaskPollingOutcome {
		t.Helper()
		client.status = status
		passes, err := db.ListPollingTasks(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, task := range passes {
			if task.ID != card.ID {
				continue
			}
			out, err := NewChecker(client).Check(ctx, *task.Polling, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if ok, err := db.AcceptTaskPollingOutcome(ctx, out, 123); err != nil || !ok {
				t.Fatalf("persist %s: %v %v", status, ok, err)
			}
			return out
		}
		t.Fatalf("missing poller %s", card.ID)
		return model.TaskPollingOutcome{}
	}
	if out := check(""); !out.Waiting || out.Terminal {
		t.Fatalf("unknown lifecycle: %+v", out)
	}
	if out := check("discarded"); out.Waiting || out.Terminal || len(out.Events) != 0 {
		t.Fatalf("close should record the stop and keep merge → Done: %+v", out)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	client.checks = []arcanumreview.PRCheck{failedCheck()}
	if out := check("open"); len(out.Events) != 0 || client.checkReads != 0 {
		t.Fatalf("reopen revived the closed feedback wait: %+v, detail reads %d", out, client.checkReads)
	}
	if out := check("merged"); out.RuleID != "merged" || len(out.Events) != 1 {
		t.Fatalf("separate merge rule did not survive: %+v", out)
	}
	found, err := db.GetTask(ctx, card.ID)
	if err != nil || found.Column != model.TaskDone || len(found.Requests) != 0 {
		t.Fatalf("after merge: %+v %v", found, err)
	}
}

type sectionFeedbackPR struct {
	fakePR
	common     string
	checks     []arcanumreview.PRCheck
	checkReads int
}

func (p *sectionFeedbackPR) ReadPRSnapshot(_ context.Context, id int64) (arcanumreview.PRSnapshot, error) {
	p.calls++
	return arcanumreview.PRSnapshot{ID: id, Status: p.status, PublishedDiffID: id, HeadCommit: "head",
		Author: arcanumreview.PRIdentity{Name: "alice"}, CommonStatus: p.common}, nil
}

func (p *sectionFeedbackPR) ReadPRChecks(context.Context, int64) ([]arcanumreview.PRCheck, error) {
	p.checkReads++
	return p.checks, nil
}

func TestPRSectionFeedbackFirstAndLaterUseSameAction(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state.db")
	db, err := storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { db.Close() }()
	source, err := db.BootstrapTaskSource(ctx, model.TaskSourceImport{PRSection: true, Key: "arcanum_changes", Title: "Feedback",
		Definition: model.TaskDefinition{Title: "{{pr_title}}", Config: model.TaskConfig{InitialPrompt: "Fix {{pr_url}}"}},
		Polling: model.TaskPolling{Type: TypeChanges, Mode: model.PollingRepeat,
			Config: jsonBytes(Config{Login: "alice", CheckMergeFailures: true})}})
	if err != nil {
		t.Fatal(err)
	}
	discover := func(id string) *model.Task {
		t.Helper()
		batch := model.PRSectionBatch{SourceID: source.ID, Generation: source.Polling.Generation, ObservedAt: model.NowString(),
			Candidates: []model.PRSectionCandidate{{ID: id, Title: "Changed", Author: "alice", Head: "head"}}}
		if count, err := db.AcceptPRSections(ctx, []model.PRSectionBatch{batch}, 123); err != nil || count != 1 {
			t.Fatalf("discovery: %d %v", count, err)
		}
		tasks, err := db.ListTasks(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, task := range tasks {
			if task.ArcanumPRID == id {
				return &task
			}
		}
		t.Fatalf("missing PR card %s", id)
		return nil
	}
	card := discover("42")
	if card.Column != model.TaskPollingColumn || len(card.Requests) != 0 || card.ThreadID != "" {
		t.Fatalf("discovery should only arm the rules: %+v", card)
	}
	savedRules := string(card.Polling.Config)
	client := &sectionFeedbackPR{common: "waiting_for_changes", checks: []arcanumreview.PRCheck{failedCheck()}}
	client.status = "open"
	check := func(want int) {
		t.Helper()
		out, err := NewChecker(client).Check(ctx, *card.Polling, time.Now())
		if err != nil || len(out.Events) != want || (want != 0 && out.RuleID != model.PRFeedbackRuleID) {
			t.Fatalf("expected %d feedback events: %+v %v", want, out, err)
		}
		if ok, err := db.AcceptTaskPollingOutcome(ctx, out, 123); err != nil || !ok {
			t.Fatalf("persist feedback: %v %v", ok, err)
		}
		card, err = db.GetTask(ctx, card.ID)
		if err != nil {
			t.Fatal(err)
		}
	}
	check(1)
	if len(card.Requests) != 1 || card.Column != model.TaskTODO ||
		card.Requests[0].Prompt != "Fix https://a.yandex-team.ru/review/42" || card.Requests[0].Status != model.ExternalLaunchPendingApproval {
		t.Fatalf("first required check/change request: %+v", card)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	card, err = db.MoveTask(ctx, card.ID, model.MoveTaskInput{ExpectedVersion: card.Version, Column: model.TaskPollingColumn})
	if err != nil {
		t.Fatal(err)
	}
	check(0)
	if len(card.Requests) != 1 {
		t.Fatalf("same observation created a duplicate request: %+v", card.Requests)
	}
	client.common, client.checks = "waiting_for_review", nil
	check(0)
	client.common = "waiting_for_changes"
	check(1)
	if len(card.Requests) != 2 || card.Requests[1].Prompt != card.Requests[0].Prompt || string(card.Polling.Config) != savedRules {
		t.Fatalf("later event changed saved action: %+v", card)
	}

	p := *source.Polling
	p.Config = json.RawMessage(`{"login":"alice","on_discovery":"immediate"}`)
	source, err = db.SetTaskPolling(ctx, source.ID, model.SetTaskPollingInput{ExpectedVersion: source.Version, Polling: p})
	if err != nil {
		t.Fatal(err)
	}
	immediate := discover("43")
	if immediate.Column != model.TaskTODO || len(immediate.Requests) != 1 ||
		immediate.Requests[0].Prompt != "Fix https://a.yandex-team.ru/review/43" {
		t.Fatalf("immediate mode must reuse feedback action: %+v", immediate)
	}
}

func TestPRSectionClosedFeedbackDropsSharedDetailDemand(t *testing.T) {
	ctx := context.Background()
	db, err := storage.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	commands := &sectionDemandCommands{}
	reader := arcanumreview.NewSharedReader(arcanumreview.NewCLIClient("ya", commands), db)
	checker := NewChecker(reader)
	action := model.TaskPollingAction{Type: model.PollingReturnTask}
	cfg := model.PollingRulesConfig{Rules: []model.PollingRule{
		{ID: model.PRFeedbackRuleID, Type: TypePRWait, Action: action,
			Config: jsonBytes(Config{PRID: "42", Author: "alice", ConditionGroups: [][]string{{ConditionMergeChecks}, {ConditionAnswered}}})},
		{ID: "merged", Type: TypePRWait, Action: model.TaskPollingAction{Type: model.PollingReturnTask, Column: model.TaskDone},
			Config: jsonBytes(Config{PRID: "42", Author: "alice", ConditionGroups: [][]string{{ConditionMerged}}})},
	}}
	state := model.PollingRulesCursor{Generation: 1, Rules: map[string]model.PollingRuleState{
		model.PRFeedbackRuleID: {Cursor: jsonBytes(PRCursor{Generation: 1, FeedbackClosed: true})},
	}}
	p := model.TaskPolling{TaskID: "feedback", SourceKey: "arcanum_changes:42", Generation: 1, Type: model.PollingRules,
		Mode: model.PollingOnce, Action: action, Config: jsonBytes(cfg), Cursor: jsonBytes(state)}
	tasks := []model.Task{{Column: model.TaskPollingColumn, Polling: &p}}
	for _, want := range [][]string{{"search"}, {"search", "comments", "checks"}} {
		if err := checker.Prepare(ctx, tasks); err != nil {
			t.Fatal(err)
		}
		if err := reader.SearchOnce(ctx); err != nil {
			t.Fatal(err)
		}
		if err := reader.SlowOnce(ctx); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(commands.calls, want) {
			t.Fatalf("generation %d sent %v, want %v", p.Generation, commands.calls, want)
		}
		p.Generation++
	}
}

type sectionDemandCommands struct{ calls []string }

func (r *sectionDemandCommands) Run(_ context.Context, _ string, args ...string) ([]byte, error) {
	switch {
	case slices.Contains(args, "search"):
		r.calls = append(r.calls, "search")
		return []byte(`{"review_requests":[{"id":42,"author":{"name":"alice"},"full_status":"open",
			"common_status":"waiting_for_review","active_diff_set":{"id":9},"diff_sets":[{"id":9,"status":"published"}]}],"total_count":1}`), nil
	case slices.Contains(args, "comments"):
		r.calls = append(r.calls, "comments")
		return []byte(`[]`), nil
	case slices.Contains(args, "checks"):
		r.calls = append(r.calls, "checks")
		return []byte(`{"checks":[]}`), nil
	default:
		return nil, fmt.Errorf("unexpected CLI call: %v", args)
	}
}
