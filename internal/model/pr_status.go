package model

import (
	_ "embed"
	"encoding/json"
)

// CommonStatus and ReviewRequestFullStatus from Arcanum. The board reads the same catalog.
//
//go:embed pr_statuses.json
var prStatusCatalog []byte

var prStatuses map[string]struct{ Label string }

func init() {
	if err := json.Unmarshal(prStatusCatalog, &prStatuses); err != nil {
		panic(err)
	}
}

func PRStatusLabel(lifecycle, common string) string {
	state := common
	if state == "" || lifecycle == "merged" || lifecycle == "discarded" {
		state = lifecycle
	}
	if status, ok := prStatuses[state]; ok {
		return status.Label
	}
	return state
}
