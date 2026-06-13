package session

import (
	"context"
	"testing"

	"github.com/2kclo3/JLUDrip/internal/session/sessiontest"
)

func TestChallengeTimeoutBacksOffAndCanCancel(t *testing.T) {
	client, server := newTestClient(t, sessiontest.ChallengeTimeouts(100), nil)
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := runClient(t, client, ctx)
	waitFor(t, func() bool { return server.Stats().Challenges >= 2 }, "challenge retry")
	if client.State() != StateReconnecting && client.State() != StateChallenging {
		t.Fatalf("unexpected state %s", client.State())
	}
	cancel()
	if err := waitRun(t, done); err != nil {
		t.Fatal(err)
	}
	assertServerClean(t, server)
}

func TestLoginShortPacketReconnectsWithoutPanic(t *testing.T) {
	client, server := newTestClient(t, sessiontest.LoginShortPacket(), nil)
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := runClient(t, client, ctx)
	waitFor(t, func() bool { return client.Generation() >= 1 && server.Stats().Logins >= 2 }, "login after short response")
	cancel()
	if err := waitRun(t, done); err != nil {
		t.Fatal(err)
	}
	assertServerClean(t, server)
}
