package model

import "testing"

func TestPRStatusLabel(t *testing.T) {
	for _, tt := range []struct{ lifecycle, common, want string }{
		{"open", "merging", "Merging"}, {"merging", "", "Merging"},
		{"open", "merge_failed", "Merge failed"}, {"open", "shipped", "Shipped"},
		{"merged", "merging", "Merged"}, {"discarded", "draft", "Discarded"},
		{"open", "", "Open"}, {"open", "unknown", "Status unknown"},
		{"open", "new_arc_state", "new_arc_state"}, {"", "", ""},
	} {
		if got := PRStatusLabel(tt.lifecycle, tt.common); got != tt.want {
			t.Errorf("PRStatusLabel(%q, %q) = %q, want %q", tt.lifecycle, tt.common, got, tt.want)
		}
	}
}
