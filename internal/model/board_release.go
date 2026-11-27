package model

import (
	"encoding/json"
	"slices"
)

const PollingRelease = "release_prod"

// BoardRelease describes a release attempt or the assembling group of a process.
type BoardRelease struct {
	Key     string `json:"key"`
	Process string `json:"process"`
	Version string `json:"version,omitempty"`
	Status  string `json:"status"`
	URL     string `json:"url,omitempty"`
}

func HasReleasePolling(p *TaskPolling) bool {
	if p == nil {
		return false
	}
	if p.Type == PollingRelease {
		return true
	}
	var cfg PollingRulesConfig
	if p.Type == PollingRules && json.Unmarshal(p.Config, &cfg) == nil {
		for _, rule := range cfg.Rules {
			if rule.Type == PollingRelease {
				return true
			}
		}
	}
	return false
}

// PRWatchGroupsDuringReleaseWait drops merge groups that would move a card to Done before its release check.
func (r PollingRule) PRWatchGroupsDuringReleaseWait(groups [][]string) [][]string {
	if r.Type != "pr_wait" || r.Action.Column != TaskDone {
		return groups
	}
	return slices.DeleteFunc(slices.Clone(groups), func(group []string) bool { return slices.Contains(group, "pr_merged") })
}
