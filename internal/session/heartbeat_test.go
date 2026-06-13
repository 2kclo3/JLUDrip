package session

import (
	"context"
	"testing"
	"time"

	"github.com/2kclo3/JLUDrip/internal/session/sessiontest"
)

func TestHeartbeatFailuresRebuildSession(t *testing.T) {
	client, server := newTestClient(t, sessiontest.HeartbeatFailures(1, 2), nil)
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := runClient(t, client, ctx)
	waitForState(t, client, StateReconnecting)
	waitFor(t, func() bool {
		stats := server.Stats()
		return client.Generation() >= 2 && stats.Logins >= 2 && stats.SuccessfulRounds >= 2
	}, "session rebuild after heartbeat failures")
	cancel()
	if err := waitRun(t, done); err != nil {
		t.Fatal(err)
	}
	if server.Stats().Challenges < 3 {
		t.Fatalf("expected login challenges plus logout challenge: %+v", server.Stats())
	}
	assertServerClean(t, server)
}

func waitForState(t *testing.T, client *Client, wanted State) {
	t.Helper()
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	for {
		select {
		case state := <-client.States():
			if state == wanted {
				return
			}
		case <-timer.C:
			t.Fatalf("timed out waiting for state %s", wanted)
		}
	}
}

func TestBestEffortLogoutTimeoutIsBounded(t *testing.T) {
	client, server := newTestClient(t, sessiontest.Scenario{DropLogoutResponse: true}, nil)
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := runClient(t, client, ctx)
	waitFor(t, func() bool { return client.State() == StateOnline }, "online state")
	start := time.Now()
	cancel()
	if err := waitRun(t, done); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > 300*time.Millisecond {
		t.Fatalf("best-effort logout took %s", elapsed)
	}
	if server.Stats().Logouts != 1 {
		t.Fatalf("logout count = %d", server.Stats().Logouts)
	}
	assertServerClean(t, server)
}

func TestIgnoredKeep40ExtraStillMaintainsOnline(t *testing.T) {
	client, server := newTestClient(t, sessiontest.Scenario{IgnoreKeep40Extra: true}, nil)
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := runClient(t, client, ctx)
	waitFor(t, func() bool { return server.Stats().SuccessfulRounds >= 1 }, "heartbeat after ignored extra")
	cancel()
	if err := waitRun(t, done); err != nil {
		t.Fatal(err)
	}
	assertServerClean(t, server)
}
