package model

import "time"

// BoardPRInfo is display metadata from a positive identity-checked read.
type BoardPRInfo struct {
	ID              string
	Lifecycle       string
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
