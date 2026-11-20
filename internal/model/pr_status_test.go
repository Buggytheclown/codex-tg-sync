package model

import "testing"

func TestPRStatusLabelConflicts(t *testing.T) {
	if got := PRStatusLabel("open", "conflicts"); got != "Conflicts" {
		t.Fatalf("conflicts label = %q", got)
	}
}
