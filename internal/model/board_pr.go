package model

import "time"

// PRTicketObservation describes a PR in the current personal lists.
type PRTicketObservation struct {
	ID      string
	Tickets []string
	Fresh   bool
}

// BoardPRInfo is display metadata from a positive identity-checked read.
type BoardPRInfo struct {
	MergeCommit     string
	Archived        bool
	ReleaseCheck    bool
	ID              string
	Lifecycle       string
	CommonStatus    string
	Summary         string
	URL             string
	Author          string
	UpdatedAt       time.Time
	ObservedAt      time.Time
	LookupFailed    bool
	HasMergedHeader bool
	Active          bool
	Outgoing        bool
	Assigned        bool
}

// PRTicketMatch comes from a complete ticket-scoped Arcanum search.
type PRTicketMatch struct {
	ID       string
	MergedAt time.Time
}
