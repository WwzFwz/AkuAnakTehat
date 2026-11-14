package kafka

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"
)

// endingLead returns at once, like a poll loop that a newer producer fenced.
func endingLead(calls chan<- string) LeadFunc {
	return func(_ context.Context, source string) { calls <- source }
}

func newTestElection(lead LeadFunc) (*Election, context.CancelFunc) {
	election := NewElection(ElectionConfig{Sources: []string{"BMKG", "PVMBG"}, RestartBackoff: 10 * time.Millisecond,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), OnChange: func(string, bool) {}}, lead)
	ctx, cancel := context.WithCancel(context.Background())
	election.parent = ctx
	return election, cancel
}

func waitForCall(t *testing.T, calls <-chan string) {
	t.Helper()
	select {
	case <-calls:
	case <-time.After(2 * time.Second):
		t.Fatal("the leader loop was not started")
	}
}

func TestLeaderLoopRestartsWhileThePartitionIsStillOwned(t *testing.T) {
	calls := make(chan string, 8)
	election, cancel := newTestElection(endingLead(calls))
	defer cancel()

	election.start("PVMBG")

	waitForCall(t, calls)
	waitForCall(t, calls)
	election.stop("PVMBG")
}

func TestRevokedLeaderDoesNotRestart(t *testing.T) {
	calls := make(chan string, 8)
	election, cancel := newTestElection(endingLead(calls))
	defer cancel()
	election.config.RestartBackoff = time.Hour

	election.start("PVMBG")
	waitForCall(t, calls)
	stopped := make(chan struct{})
	go func() {
		election.stop("PVMBG")
		close(stopped)
	}()

	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("stop waited for the restart backoff instead of ending the term")
	}
	if len(calls) != 0 {
		t.Fatalf("leader loop ran again after the partition was revoked")
	}
}
