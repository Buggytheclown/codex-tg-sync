package model

import "encoding/json"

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
