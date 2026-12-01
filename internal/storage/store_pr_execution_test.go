package storage

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/mideco-tech/codex-tg/internal/model"
)

func TestPRProcessExecutionOverridesMigrationAndSave(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "board.sqlite")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	draft := model.PRProcess{ID: uuid.NewString(), Name: "Explain", ChatName: "Explain", Prompt: "Previous prompt", Kind: "custom"}
	previous, err := store.SavePRProcess(ctx, draft)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`ALTER TABLE pr_processes DROP COLUMN execution_cwd;
		ALTER TABLE pr_processes DROP COLUMN execution_model;
		ALTER TABLE pr_processes DROP COLUMN execution_reasoning_effort`); err != nil {
		t.Fatal(err)
	}
	store.Close()
	store, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	menu, err := store.PRProcesses(ctx, "")
	if err != nil || len(menu.Processes) != 1 || !reflect.DeepEqual(menu.Processes[0], previous) {
		t.Fatalf("migrated catalog: %+v, %v", menu, err)
	}
	effort := "high"
	overrides := model.PRProcessExecutionOverrides{CWD: t.TempDir(), Model: "review-model", ReasoningEffort: &effort}
	previous.ExecutionOverrides = &overrides
	saved, err := store.SavePRProcess(ctx, previous)
	if err != nil || saved.ExecutionOverrides == nil || !reflect.DeepEqual(*saved.ExecutionOverrides, overrides) {
		t.Fatalf("saved overrides: %+v, %v", saved, err)
	}
	saved.ExecutionOverrides = nil // An older UI updates only existing fields.
	saved.Prompt = "New prompt"
	saved, err = store.SavePRProcess(ctx, saved)
	if err != nil || saved.Version != 3 || saved.ExecutionOverrides == nil || !reflect.DeepEqual(*saved.ExecutionOverrides, overrides) {
		t.Fatalf("old client save: %+v, %v", saved, err)
	}
	saved.ExecutionOverrides = &model.PRProcessExecutionOverrides{Model: overrides.Model}
	saved, err = store.SavePRProcess(ctx, saved)
	if err != nil || saved.ExecutionOverrides == nil || saved.ExecutionOverrides.CWD != "" || saved.ExecutionOverrides.Model != overrides.Model || saved.ExecutionOverrides.ReasoningEffort == nil || *saved.ExecutionOverrides.ReasoningEffort != effort {
		t.Fatalf("clear cwd only: %+v, %v", saved, err)
	}
	// Clearing the third field is distinct from an older client omitting it.
	clearEffort := ""
	saved.ExecutionOverrides.ReasoningEffort = &clearEffort
	saved, err = store.SavePRProcess(ctx, saved)
	if err != nil || saved.ExecutionOverrides == nil ||
		saved.ExecutionOverrides.Model != overrides.Model || saved.ExecutionOverrides.ReasoningEffort != nil {
		t.Fatalf("clear reasoning: %+v, %v", saved, err)
	}
	saved.ExecutionOverrides = &model.PRProcessExecutionOverrides{CWD: "relative"}
	if _, err = store.SavePRProcess(ctx, saved); err == nil {
		t.Fatal("accepted relative directory")
	}
	draft.ID = uuid.NewString()
	draft.ExecutionOverrides = &overrides
	created, err := store.SavePRProcess(ctx, draft)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := store.SavePRProcess(ctx, draft)
	if err != nil || !reflect.DeepEqual(replay, created) {
		t.Fatalf("override create replay: %+v, %v", replay, err)
	}
}

func TestPRProcessExecutionPreviewMatchesLaunch(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	baseCWD, reviewCWD, sourceCWD, newCWD := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	store.SetTaskExecutionDefaults(model.TaskExecutionSettings{CWD: baseCWD})
	menu, err := store.PRProcesses(ctx, reviewCWD)
	if err != nil || menu.ExecutionDefaults["review"].CWD.Value != reviewCWD {
		t.Fatalf("review without source: %+v, %v", menu, err)
	}
	source, err := store.CreateTask(ctx, model.CreateTaskInput{Title: "PR review", SourceKey: "source:arcanum_review", Column: model.TaskTODO})
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.db.Exec(`INSERT INTO arcanum_board_pr(pr_id,lifecycle,summary,url,author,updated_at,observed_at)
		VALUES('42','open','Own PR','','alice','','')`)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, kind, execution, cwd, cwdOrigin, modelID, modelOrigin string
	}{
		{"custom", "custom", `{}`, baseCWD, "external_default", "", "codex_default"},
		{"review setting missing", "review", `{"model":"source-model"}`, reviewCWD, "review_default", "source-model", "review_source"},
		{"legacy whitespace", "review", `{"cwd":" ","model":" "}`, " ", "codex_default", " ", "codex_default"},
		{"review setting empty", "review", `{"cwd":""}`, baseCWD, "external_default", "", "codex_default"},
		{"review source", "review", string(settingJSON(map[string]string{"cwd": sourceCWD})), sourceCWD, "review_source", "", "codex_default"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			action := `{"type":"create_task","child_definition":{"config":{"execution":` + tc.execution + `}}}`
			_, err := store.db.Exec(`INSERT INTO task_polling(task_id,type,mode,config_json,action_json,generation)
				VALUES(?,'pr_review_source','repeat','{}',?,1) ON CONFLICT(task_id) DO UPDATE SET action_json=excluded.action_json`, source.ID, action)
			if err != nil {
				t.Fatal(err)
			}
			process, err := store.SavePRProcess(ctx, model.PRProcess{Kind: tc.kind, Name: tc.name, ChatName: "Review", Prompt: "Prompt"})
			if err != nil {
				t.Fatal(err)
			}
			menu, err := store.PRProcesses(ctx, reviewCWD)
			if err != nil {
				t.Fatal(err)
			}
			defaults := menu.ExecutionDefaults[tc.kind]
			if defaults.Unavailable || defaults.CWD.Value != strings.TrimSpace(tc.cwd) || defaults.CWD.Source != tc.cwdOrigin ||
				defaults.Model.Value != strings.TrimSpace(tc.modelID) || defaults.Model.Source != tc.modelOrigin {
				t.Fatalf("preview: %+v", defaults)
			}
			in := model.RunPRProcess{ProcessID: process.ID, Version: process.Version, Intent: uuid.NewString()}
			run, err := store.RunPRProcess(ctx, "42", in, reviewCWD, 1, "alice")
			if err != nil {
				t.Fatal(err)
			}
			request, err := store.GetExternalLaunchRequest(ctx, run.RequestID)
			if err != nil || request == nil || request.CWD != strings.TrimSpace(tc.cwd) || request.Model != strings.TrimSpace(tc.modelID) {
				t.Fatalf("accepted request: %+v, %v", request, err)
			}
			rerunCWD := tc.cwd
			if tc.kind == "review" {
				nextExecution := settingJSON(map[string]string{"cwd": newCWD, "model": "new-source-model", "reasoning_effort": "medium"})
				nextAction := `{"child_definition":{"config":{"execution":` + string(nextExecution) + `}}}`
				if _, err := store.db.Exec(`UPDATE task_polling SET action_json=? WHERE task_id=?`, nextAction, source.ID); err != nil {
					t.Fatal(err)
				}
				rerunCWD = newCWD
			}
			effort := "high"
			process.ExecutionOverrides = &model.PRProcessExecutionOverrides{Model: "explicit-model", ReasoningEffort: &effort}
			process, err = store.SavePRProcess(ctx, process)
			if err != nil {
				t.Fatal(err)
			}
			rerun, err := store.RunPRProcess(ctx, "42", model.RunPRProcess{ProcessID: process.ID, Version: process.Version, Intent: uuid.NewString(), Previous: run.TaskID}, reviewCWD, 1, "alice")
			if err != nil {
				t.Fatal(err)
			}
			updated, err := store.GetExternalLaunchRequest(ctx, rerun.RequestID)
			if err != nil || updated == nil || updated.CWD != rerunCWD || updated.Model != "explicit-model" || updated.ReasoningEffort != effort {
				t.Fatalf("new accepted request: %+v, %v", updated, err)
			}
			process.ExecutionOverrides = &model.PRProcessExecutionOverrides{CWD: sourceCWD, Model: "explicit-model"}
			process, err = store.SavePRProcess(ctx, process)
			if err != nil {
				t.Fatal(err)
			}
			clearEffort := ""
			process.ExecutionOverrides = &model.PRProcessExecutionOverrides{CWD: sourceCWD, ReasoningEffort: &clearEffort}
			process, err = store.SavePRProcess(ctx, process)
			if err != nil {
				t.Fatal(err)
			}
			withInheritedModel, err := store.RunPRProcess(ctx, "42", model.RunPRProcess{
				ProcessID: process.ID, Version: process.Version, Intent: uuid.NewString(), Previous: rerun.TaskID,
			}, reviewCWD, 1, "alice")
			if err != nil {
				t.Fatal(err)
			}
			wantModel, wantEffort := "", ""
			if tc.kind == "review" {
				wantModel, wantEffort = "new-source-model", "medium"
			}
			cleared, err := store.GetExternalLaunchRequest(ctx, withInheritedModel.RequestID)
			if err != nil || cleared == nil || cleared.CWD != sourceCWD || cleared.Model != wantModel || cleared.ReasoningEffort != wantEffort {
				t.Fatalf("explicit CWD with inherited model: %+v, %v", cleared, err)
			}
			replay, err := store.RunPRProcess(ctx, "42", in, reviewCWD, 1, "alice")
			if err != nil || replay.RequestID != run.RequestID {
				t.Fatalf("replayed intent: %+v, %v", replay, err)
			}
			frozen, err := store.GetExternalLaunchRequest(ctx, replay.RequestID)
			if err != nil || frozen == nil || frozen.CWD != strings.TrimSpace(tc.cwd) || frozen.Model != strings.TrimSpace(tc.modelID) {
				t.Fatalf("frozen request after settings changed: %+v, %v", frozen, err)
			}
		})
	}
	if _, err = store.db.Exec(`UPDATE task_polling SET action_json='{"child_definition":{"config":{"execution":{"model":42}}}}' WHERE task_id=?`, source.ID); err != nil {
		t.Fatal(err)
	}
	menu, err = store.PRProcesses(ctx, reviewCWD)
	if err != nil || len(menu.Processes) != 5 || !menu.ExecutionDefaults["review"].Unavailable || menu.ExecutionDefaults["custom"].CWD.Value != baseCWD {
		t.Fatalf("catalog with bad review source: %+v, %v", menu, err)
	}
}
