package session

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/2kclo3/JLUDrip/internal/session/sessiontest"
)

type safeLogBuffer struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (b *safeLogBuffer) Write(data []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.Write(data)
}

func (b *safeLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.String()
}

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

func TestHeartbeatLogMultipleRounds(t *testing.T) {
	var logs safeLogBuffer
	client, server := newTestClient(t, sessiontest.NormalScenario(), &logs)
	client.config.LogHeartbeats = true
	client.config.HeartbeatLogEvery = 1
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := runClient(t, client, ctx)
	waitFor(t, func() bool { return strings.Contains(logs.String(), "round=2") }, "two heartbeat summaries")
	cancel()
	if err := waitRun(t, done); err != nil {
		t.Fatal(err)
	}
	output := logs.String()
	for _, required := range []string{"heartbeat summary", "round=1", "round=2", "successful=2", "failed=0", "keep40_extra_count=1", "last_duration_ms=", "summary_interval=1"} {
		if !strings.Contains(output, required) {
			t.Fatalf("heartbeat log missing %q: %s", required, output)
		}
	}
	assertSessionHeartbeatLogRedacted(t, output)
}

func TestHeartbeatDefaultSummaryEvery100Rounds(t *testing.T) {
	var logs safeLogBuffer
	client, server := newTestClient(t, sessiontest.NormalScenario(), &logs)
	client.config.LogHeartbeats = true
	client.config.HeartbeatInterval = time.Millisecond
	client.config.MaxHeartbeatRounds = 100
	defer server.Close()
	if err := client.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	output := logs.String()
	for _, required := range []string{"heartbeat summary", "round=100", "successful=100", "failed=0", "keep40_extra_count=10", "summary_interval=100"} {
		if !strings.Contains(output, required) {
			t.Fatalf("heartbeat summary missing %q: %s", required, output)
		}
	}
	if strings.Contains(output, "round=99") || strings.Count(output, "heartbeat summary") != 1 {
		t.Fatalf("unexpected summary cadence: %s", output)
	}
	assertSessionHeartbeatLogRedacted(t, output)
}

func TestHeartbeatFailureLogRetry(t *testing.T) {
	var logs safeLogBuffer
	client, server := newTestClient(t, sessiontest.HeartbeatFailures(1, 1), &logs)
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := runClient(t, client, ctx)
	waitFor(t, func() bool {
		return strings.Contains(logs.String(), "heartbeat failed") && server.Stats().SuccessfulRounds >= 2
	}, "heartbeat failure retry log")
	cancel()
	if err := waitRun(t, done); err != nil {
		t.Fatal(err)
	}
	output := logs.String()
	for _, required := range []string{"heartbeat failed", "attempt=2", "successful_round=1", "error_class=timeout", "consecutive_failures=1", "next_action=retry"} {
		if !strings.Contains(output, required) {
			t.Fatalf("heartbeat failure log missing %q: %s", required, output)
		}
	}
	assertSessionHeartbeatLogRedacted(t, output)
}

func TestHeartbeatFailureThresholdLogsReauthentication(t *testing.T) {
	var logs safeLogBuffer
	client, server := newTestClient(t, sessiontest.HeartbeatFailures(0, 2), &logs)
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := runClient(t, client, ctx)
	waitFor(t, func() bool {
		output := logs.String()
		return strings.Contains(output, "heartbeat failure threshold reached; reauthenticating") &&
			strings.Contains(output, "reauthenticating") &&
			client.Generation() >= 2
	}, "heartbeat threshold reauthentication")
	cancel()
	if err := waitRun(t, done); err != nil {
		t.Fatal(err)
	}
	output := logs.String()
	for _, required := range []string{"consecutive_failures=2", "next_action=reauthenticate", "reason=heartbeat_failure"} {
		if !strings.Contains(output, required) {
			t.Fatalf("threshold log missing %q: %s", required, output)
		}
	}
	assertSessionHeartbeatLogRedacted(t, output)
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

func assertSessionHeartbeatLogRedacted(t *testing.T, output string) {
	t.Helper()
	lower := strings.ToLower(output)
	for _, forbidden := range []string{
		"synthetic_user", "synthetic-secret", "02:00:00:00:00:01", "192.0.2.10",
		"salt", "md5a", "tail1", "tail2", "raw packet", "raw_packet", "packet hex", "packet_hex",
	} {
		if strings.Contains(lower, strings.ToLower(forbidden)) {
			t.Fatalf("session heartbeat log contains %q: %s", forbidden, output)
		}
	}
}
