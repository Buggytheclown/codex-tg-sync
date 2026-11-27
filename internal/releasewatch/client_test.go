package releasewatch

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestCDReadEventsReportCommandOutcome(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX shell to stand in for ya")
	}
	bin := filepath.Join(t.TempDir(), "ya")
	script := `#!/bin/sh
case "$8" in
  list_releases) printf '%s\n' '{"result":{"content":[{"text":"{\"releases\":[]}"}]}}' ;;
  *) exit 1 ;;
esac
`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	var events []ReadEvent
	c := cli{ya: bin, observe: func(event ReadEvent) { events = append(events, event) }}
	process := Process{Name: "Payments"}
	if _, err := c.list(context.Background(), process, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := c.free(context.Background(), process, freeCursor{}); err == nil {
		t.Fatal("expected command failure")
	}
	if len(events) != 4 {
		t.Fatalf("expected two events per invocation, got %+v", events)
	}
	for i, method := range []string{"list_releases", "get_free_commits"} {
		start, finish := events[2*i], events[2*i+1]
		if start.Phase != "start" || finish.Phase != "finish" || start.Method != method || finish.Method != method ||
			start.Process != process.Name || finish.Process != process.Name || start.StartedAt.IsZero() ||
			start.StartedAt != finish.StartedAt || finish.Duration <= 0 || finish.Success != (i == 0) {
			t.Fatalf("unexpected events: %+v %+v", start, finish)
		}
	}
}
