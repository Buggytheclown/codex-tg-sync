package polling

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/mideco-tech/codex-tg/internal/arcanumreview"
	"slices"
	"time"
)

// Cursor carries the last accepted instruction's head/status and consumed
// replies. Arming refreshes tracked open issues, but never overwrites the head
// before comparing: changes while the user reviewed results must stay visible.
type PRCursor struct {
	FeedbackClosed    bool                     `json:"feedback_closed,omitempty"`
	Terminal          bool                     `json:"terminal,omitempty"`
	ObservedErrors    map[string]string        `json:"observed_errors,omitempty"`
	Observations      map[string]string        `json:"observations,omitempty"`
	CommentGeneration *int64                   `json:"comment_generation,omitempty"`
	Matches           map[string]string        `json:"matches,omitempty"`
	HeadCommit        string                   `json:"head_commit"`
	CommonStatus      string                   `json:"common_status"`
	Generation        int64                    `json:"generation"`
	Tracked           []int64                  `json:"tracked"`
	ConsumedReplies   []int64                  `json:"consumed_replies"`
	Since             string                   `json:"since,omitempty"`
	ChecksDiffID      int64                    `json:"checks_diff_id,omitempty"`
	FailedChecks      []arcanumreview.CheckKey `json:"failed_checks,omitempty"`
}

func ComparePR(cfg Config, old PRCursor, current arcanumreview.PRSnapshot, generation int64) (PRCursor, []string) {
	grouped := len(cfg.ConditionGroups) > 0
	commentsReady := current.Coverage == nil || current.Coverage.Comments
	checksReady := current.Coverage == nil || current.Coverage.Checks
	if grouped && current.Coverage != nil {
		commentsUsed, checksUsed := false, false
		for _, g := range cfg.ConditionGroups {
			if !groupCovered(g, current) {
				continue
			}
			commentsUsed = commentsUsed || slices.Contains(g, ConditionAnswered) || slices.Contains(g, ConditionResolved)
			checksUsed = checksUsed || slices.Contains(g, ConditionMergeChecks)
		}
		commentsReady = commentsReady && commentsUsed
		checksReady = checksReady && checksUsed
	}
	cfg.Conditions = conditions(cfg)
	wantsAnswers := slices.Contains(cfg.Conditions, ConditionAnswered)
	wantsResolutions := slices.Contains(cfg.Conditions, ConditionResolved)
	needsComments := wantsAnswers || wantsResolutions
	commentGeneration := old.Generation
	if old.CommentGeneration != nil {
		commentGeneration = *old.CommentGeneration
	}
	next := old
	next.Terminal = old.Terminal || current.Status == "merged"
	next.Observations = map[string]string{}
	for k, v := range old.Observations {
		next.Observations[k] = v
	}
	if current.Coverage != nil {
		for key, ready := range current.Coverage.Groups {
			if ready {
				var group []string
				_ = json.Unmarshal([]byte(key), &group)
				next.Observations[key] = observationTime(group, current).UTC().Format(time.RFC3339Nano)
			}
		}
	}
	comments := map[int64]arcanumreview.PRComment{}
	for _, c := range current.Comments {
		comments[c.ID] = c
	}
	// At each explicit arm capture current issues, including ones created during
	// the preceding LLM pass. Keep an already tracked issue until the wait ends.
	if wantsResolutions && commentsReady && commentGeneration != generation {
		next.Tracked = nil
		for _, c := range current.Comments {
			if !c.Published() || (c.IssueStatus != "open" && !(c.IssueStatus == "resolved" && createdSince(c.CreatedAt, old.Since))) {
				continue
			}
			if wantsAnswers && c.Author.Name != cfg.Login {
				continue
			}
			next.Tracked = append(next.Tracked, c.ID)
		}
		// A response or resolution may arrive before rearming; previously known
		// tracked IDs still belong to this cycle unless already consumed.
		next.Tracked = appendUnique(next.Tracked, old.Tracked...)
	}
	next.Generation = generation
	if needsComments && commentsReady {
		value := generation
		next.CommentGeneration = &value
	}
	if !needsComments && old.CommentGeneration == nil {
		value := old.Generation
		next.CommentGeneration = &value
	}
	reasons := []string{}
	checksChanged := false
	if checksReady && (grouped || groupCovered([]string{ConditionMergeChecks}, current)) && current.Status != "merged" && slices.Contains(cfg.Conditions, ConditionMergeChecks) {
		var failed bool
		next, failed = compareMergeChecks(next, current)
		checksChanged = failed
		if (grouped && len(arcanumreview.FailedMergeChecks(current.Checks)) > 0) || (!grouped && failed) {
			reasons = append(reasons, ConditionMergeChecks)
		}
	}

	if (grouped || groupCovered([]string{ConditionCommit}, current)) && slices.Contains(cfg.Conditions, ConditionCommit) && old.HeadCommit != "" && current.HeadCommit != "" && current.HeadCommit != old.HeadCommit {
		reasons = append(reasons, ConditionCommit)
	}
	if (grouped || groupCovered([]string{ConditionChanges}, current)) && slices.Contains(cfg.Conditions, ConditionChanges) && (grouped || (old.CommonStatus != "" && old.CommonStatus != "waiting_for_changes")) && current.CommonStatus == "waiting_for_changes" {
		reasons = append(reasons, ConditionChanges)
	}
	resolved := len(next.Tracked) > 0
	for _, id := range next.Tracked {
		issue := comments[id]
		if !issue.Published() || issue.IssueStatus != "resolved" {
			resolved = false
			break
		}
	}
	var freshReplies []int64
	if commentsReady && wantsAnswers && (grouped || groupCovered([]string{ConditionAnswered}, current)) && current.Status != "merged" {
		var answered bool
		answered, freshReplies = allMyCommentsAnswered(cfg.Login, current.Comments, comments, old.ConsumedReplies)
		if answered && (grouped || len(freshReplies) > 0) {
			reasons = append(reasons, ConditionAnswered)
		}
	}
	if commentsReady && (grouped || groupCovered([]string{ConditionResolved}, current)) && current.Status != "merged" && slices.Contains(cfg.Conditions, ConditionResolved) && resolved {
		reasons = append(reasons, ConditionResolved)
	}
	if grouped {
		if current.Status == "merged" && slices.Contains(cfg.Conditions, ConditionMerged) {
			reasons = append(reasons, ConditionMerged)
		}
		next.Matches = map[string]string{}
		for k, v := range old.Matches {
			next.Matches[k] = v
		}
		matched := []string{}
		changed := false
		for _, group := range cfg.ConditionGroups {
			if !groupCovered(group, current) {
				continue
			}
			groupID, _ := json.Marshal(group)
			delete(next.Matches, string(groupID))
			if !groupsMatch([][]string{group}, reasons) {
				continue
			}
			if len(freshReplies) == 0 && !slices.ContainsFunc(group, func(term string) bool { return term != ConditionAnswered }) {
				continue
			}
			evidence := []any{current.HeadCommit, current.PublishedDiffID}
			fresh := current.HeadCommit != "" && current.HeadCommit != old.HeadCommit
			if slices.Contains(group, ConditionChanges) {
				fresh = fresh || current.CommonStatus != old.CommonStatus
			}
			if slices.Contains(group, ConditionAnswered) {
				evidence = append(evidence, freshReplies)
				fresh = fresh || len(freshReplies) > 0
			}
			if slices.Contains(group, ConditionMergeChecks) {
				keys := []arcanumreview.CheckKey{}
				for _, check := range arcanumreview.FailedMergeChecks(current.Checks) {
					keys = append(keys, check.Key)
				}
				evidence = append(evidence, keys)
				fresh = fresh || checksChanged
			}
			data, _ := json.Marshal(evidence)
			key := fmt.Sprintf("%x", sha256.Sum256(data))
			previous, exists := old.Matches[string(groupID)]
			// Remember each group's observation independently: one OR branch recovering
			// must not replay another branch that remains true.
			next.Matches[string(groupID)] = key
			changed = changed || !exists || (previous != key && fresh)
			for _, term := range group {
				if !slices.Contains(matched, term) {
					matched = append(matched, term)
				}
			}
		}
		if changed {
			reasons = matched
		} else {
			reasons = nil
		}
	}
	if len(reasons) > 0 {
		if current.HeadCommit != "" {
			next.HeadCommit = current.HeadCommit
		}
		next.CommonStatus = current.CommonStatus
		if slices.Contains(reasons, ConditionAnswered) {
			next.ConsumedReplies = appendUnique(slices.Clone(next.ConsumedReplies), freshReplies...)
		}
		if commentsReady && needsComments && (slices.Contains(reasons, ConditionAnswered) || slices.Contains(reasons, ConditionResolved)) {
			next.Tracked = nil
		} // next explicit arm starts a fresh set, no vacuous repeats
	} else {
		// Seed unknown metadata; thereafter keep the accepted head until an event.
		if next.HeadCommit == "" {
			next.HeadCommit = current.HeadCommit
		}
		// Status is a transition observation, so remember intervening non-trigger states.
		next.CommonStatus = current.CommonStatus
	}
	return next, reasons
}

// Rebuild the answer set from the published discussion on every observation.
// Consumed replies still answer their comments, but cannot trigger a standalone
// wait twice. A later reply to the same parent also answers a follow-up there.
func allMyCommentsAnswered(login string, list []arcanumreview.PRComment, byID map[int64]arcanumreview.PRComment, consumed []int64) (bool, []int64) {
	var fresh []int64
	found := false
	for _, mine := range list {
		if !mine.Published() || mine.Author.Name != login {
			continue
		}
		found = true
		answered := false
		for _, reply := range list {
			if !reply.Published() || sameAuthor(reply.Author, mine.Author) {
				continue
			}
			if !descendsFrom(reply, mine.ID, byID) && !laterSiblingReply(reply, mine) {
				continue
			}
			answered = true
			if !slices.Contains(consumed, reply.ID) {
				fresh = appendUnique(fresh, reply.ID)
			}
		}
		if !answered {
			return false, nil
		}
	}
	slices.Sort(fresh)
	return found, fresh
}

func laterSiblingReply(reply, mine arcanumreview.PRComment) bool {
	if mine.ReplyToID == 0 || reply.ReplyToID != mine.ReplyToID {
		return false
	}
	sent, err := time.Parse(time.RFC3339Nano, reply.CreatedAt)
	posted, errMine := time.Parse(time.RFC3339Nano, mine.CreatedAt)
	return err == nil && errMine == nil && sent.After(posted)
}

func createdSince(created, since string) bool {
	c, err := time.Parse(time.RFC3339Nano, created)
	if err != nil {
		return false
	}
	s, err := time.Parse(time.RFC3339Nano, since)
	return err == nil && !c.Before(s)
}
func appendUnique(dst []int64, values ...int64) []int64 {
	for _, v := range values {
		if !slices.Contains(dst, v) {
			dst = append(dst, v)
		}
	}
	return dst
}
func sameAuthor(a, b arcanumreview.PRIdentity) bool {
	if a.UID != "" && b.UID != "" {
		return a.UID == b.UID
	}
	return a.Name == "" || b.Name == "" || a.Name == b.Name
}
func descendsFrom(reply arcanumreview.PRComment, id int64, comments map[int64]arcanumreview.PRComment) bool {
	seen := map[int64]bool{reply.ID: true}
	parent := reply.ReplyToID
	for parent != 0 && !seen[parent] {
		if parent == id {
			return true
		}
		seen[parent] = true
		c, ok := comments[parent]
		if !ok {
			return false
		}
		parent = c.ReplyToID
	}
	return false
}

func compareMergeChecks(old PRCursor, current arcanumreview.PRSnapshot) (PRCursor, bool) {
	if current.PublishedDiffID == 0 || current.Checks == nil {
		return old, false
	}
	next := old
	next.ChecksDiffID = current.PublishedDiffID
	next.FailedChecks = nil
	changed := false
	for _, check := range arcanumreview.FailedMergeChecks(current.Checks) {
		if old.ChecksDiffID != current.PublishedDiffID || !slices.Contains(old.FailedChecks, check.Key) {
			changed = true
		}
		next.FailedChecks = append(next.FailedChecks, check.Key)
	}
	// shortcut: retries entirely between polls are invisible; add run identity if the API provides it.
	return next, changed
}

func groupCovered(group []string, current arcanumreview.PRSnapshot) bool {
	if current.Coverage != nil && current.Coverage.Groups != nil && !current.Coverage.Groups[groupKey(group)] {
		return false
	}
	for _, term := range group {
		if current.Status == "merged" && (term == ConditionAnswered || term == ConditionResolved || term == ConditionMergeChecks) {
			return false
		}
		if current.Coverage == nil {
			continue
		}
		if (term == ConditionAnswered || term == ConditionResolved) && !current.Coverage.Comments {
			return false
		}
		if term == ConditionMergeChecks && !current.Coverage.Checks {
			return false
		}
	}
	return true
}

func groupKey(group []string) string { key, _ := json.Marshal(group); return string(key) }
func observationTime(group []string, s arcanumreview.PRSnapshot) time.Time {
	if s.Coverage == nil {
		return time.Time{}
	}
	at := s.Coverage.SearchAt
	if slices.Contains(group, ConditionAnswered) || slices.Contains(group, ConditionResolved) {
		at = s.Coverage.CommentsAt
	}
	if slices.Contains(group, ConditionMergeChecks) {
		if !slices.Contains(group, ConditionAnswered) && !slices.Contains(group, ConditionResolved) || s.Coverage.ChecksAt.Before(at) {
			at = s.Coverage.ChecksAt
		}
	}
	return at
}
