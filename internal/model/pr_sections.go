package model

const (
	PRFeedbackSourceKey = "source:arcanum_changes"
	PRReviewSourceKey   = "source:arcanum_review"

	PRDiscoveryImmediate = "immediate"
	PRDiscoveryWait      = "wait_for_event"
	PRSectionEvent       = "pr_section_discovered"
	PRFeedbackRuleID     = "feedback"
)

func PRSectionSource(key, kind string) bool {
	return (key == PRFeedbackSourceKey && kind == "pr_changes_source") ||
		(key == PRReviewSourceKey && kind == "pr_review_source")
}

type PRSectionCandidate struct {
	ID     string
	Title  string
	Author string
	Head   string
	Status string
}

type PRSectionBatch struct {
	SourceID   string
	Login      string
	Generation int64
	ObservedAt TimeString
	Candidates []PRSectionCandidate
}
