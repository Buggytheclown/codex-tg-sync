package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strconv"

	"github.com/mideco-tech/codex-tg/internal/model"
)

type taskFieldChange struct {
	Path   []string `json:"path"`
	Before any      `json:"before"`
	After  any      `json:"after"`
}

func taskField(name, before, after string) taskFieldChange {
	return taskFieldChange{Path: []string{name}, Before: before, After: after}
}

func saveTaskHistoryTx(ctx context.Context, tx *sql.Tx, id, kind string, data map[string]any, changes ...taskFieldChange) error {
	changed := make([]taskFieldChange, 0, len(changes))
	for _, field := range changes {
		if !reflect.DeepEqual(field.Before, field.After) {
			changed = append(changed, field)
		}
	}
	if len(changed) == 0 {
		return nil
	}
	if data == nil {
		data = make(map[string]any)
	}
	data["changes"] = changed
	return addTaskEventTx(ctx, tx, id, kind, data)
}

func taskHistoryFields(ctx context.Context, tx *sql.Tx, task *model.Task) (map[string]any, error) {
	fields := map[string]any{
		"title": task.Title, "description": task.Description, "priority": task.Priority, "column": task.Column,
		"ticket_url": task.TicketURL, "pr": task.EffectivePRID(), "thread_id": task.ThreadID, "source_url": task.SourceURL,
		"initial_prompt": task.Config.InitialPrompt, "continuation_prompt": task.Config.ContinuationPrompt,
	}
	var err error
	fields["execution"], err = historyObject(task.Config.Execution)
	if err != nil || task.Polling == nil {
		return fields, err
	}

	// Use the same effective merge settings as the editor without modifying the task used by the command.
	copy := *task
	polling := *task.Polling
	copy.Polling = &polling
	if definition := polling.Action.ChildDefinition; definition != nil && definition.Polling != nil {
		child, wait := *definition, *definition.Polling
		child.Polling = &wait
		polling.Action.ChildDefinition = &child
	}
	if err := projectMergeSettings(ctx, tx, &copy); err != nil {
		return nil, err
	}
	fields["polling"], err = historyObject(map[string]any{
		"type": polling.Type, "mode": polling.Mode, "config": polling.Config, "action": polling.Action,
	})
	return fields, err
}

func historyObject(value any) (map[string]any, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var fields map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	err = decoder.Decode(&fields)
	return fields, err
}

func recordTaskFormHistoryTx(ctx context.Context, tx *sql.Tx, id, kind string, before map[string]any) error {
	task, err := getTaskTx(ctx, tx, id)
	if err != nil {
		return err
	}
	after, err := taskHistoryFields(ctx, tx, task)
	if err != nil {
		return err
	}
	return saveTaskHistoryTx(ctx, tx, id, kind, nil, diffTaskHistory(nil, nil, before, after)...)
}

func diffTaskHistory(changes []taskFieldChange, path []string, before, after any) []taskFieldChange {
	if reflect.DeepEqual(before, after) {
		return changes
	}
	oldObject, oldIsObject := before.(map[string]any)
	newObject, newIsObject := after.(map[string]any)
	if (oldIsObject || before == nil) && (newIsObject || after == nil) && len(oldObject)+len(newObject) > 0 {
		keys := make(map[string]struct{}, len(oldObject)+len(newObject))
		for key := range oldObject {
			keys[key] = struct{}{}
		}
		for key := range newObject {
			keys[key] = struct{}{}
		}
		for _, key := range slices.Sorted(maps.Keys(keys)) {
			next := slices.Concat(path, []string{key})
			changes = diffTaskHistory(changes, next, oldObject[key], newObject[key])
		}
		return changes
	}
	if len(path) > 0 && path[len(path)-1] == "rules" {
		oldRules, oldOrder := historyRules(before)
		newRules, newOrder := historyRules(after)
		if oldRules != nil && newRules != nil {
			return diffTaskHistoryRules(changes, path, oldRules, newRules, oldOrder, newOrder)
		}
	}
	return append(changes, taskFieldChange{Path: path, Before: before, After: after})
}

func historyRules(value any) (map[string]map[string]any, []string) {
	rules, ok := value.([]any)
	if !ok && value != nil {
		return nil, nil
	}
	byID := make(map[string]map[string]any, len(rules))
	order := make([]string, 0, len(rules))
	for _, item := range rules {
		fields, _ := item.(map[string]any)
		id, _ := fields["id"].(string)
		if id == "" || byID[id] != nil {
			return nil, nil
		}
		fields = maps.Clone(fields)
		delete(fields, "id")
		byID[id] = fields
		order = append(order, id)
	}
	return byID, order
}

func diffTaskHistoryRules(changes []taskFieldChange, path []string, before, after map[string]map[string]any, oldOrder, newOrder []string) []taskFieldChange {
	var oldCommon, newCommon, oldLabels, newLabels []string
	for i, id := range oldOrder {
		label := historyRuleLabel(before[id], i)
		if after[id] == nil {
			changes = append(changes, taskFieldChange{Path: slices.Concat(path, []string{label}), Before: before[id]})
		} else {
			oldCommon, oldLabels = append(oldCommon, id), append(oldLabels, label)
		}
	}
	for i, id := range newOrder {
		label := historyRuleLabel(after[id], i)
		rulePath := slices.Concat(path, []string{label})
		if before[id] == nil {
			changes = append(changes, taskFieldChange{Path: rulePath, After: after[id]})
		} else {
			changes = diffTaskHistory(changes, rulePath, before[id], after[id])
			newCommon, newLabels = append(newCommon, id), append(newLabels, label)
		}
	}
	if !slices.Equal(oldCommon, newCommon) {
		changes = append(changes, taskFieldChange{Path: slices.Concat(path, []string{"order"}), Before: oldLabels, After: newLabels})
	}
	return changes
}

func historyRuleLabel(rule map[string]any, i int) string {
	label := "Rule " + strconv.Itoa(i+1)
	name, _ := rule["title"].(string)
	if name != "" {
		return label + " · " + name
	}
	return label
}
