package session

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	securelog "github.com/2kclo3/JLUDrip/internal/logging"
	"github.com/2kclo3/JLUDrip/internal/protocol/drcomd"
	"github.com/2kclo3/JLUDrip/internal/retry"
	"github.com/2kclo3/JLUDrip/internal/session/sessiontest"
	"github.com/2kclo3/JLUDrip/internal/transport"
)

type repeatingReader byte

func (r repeatingReader) Read(buffer []byte) (int, error) {
	for i := range buffer {
		buffer[i] = byte(r)
	}
	return len(buffer), nil
}

func newTestClient(t *testing.T, scenario sessiontest.Scenario, logWriter io.Writer) (*Client, *sessiontest.FakeServer) {
	t.Helper()
	server, err := sessiontest.NewFakeServer(scenario)
	if err != nil {
		t.Fatal(err)
	}
	clientTransport, err := transport.NewUDP(nil, server.Addr(), 30*time.Millisecond)
	if err != nil {
		server.Close()
		t.Fatal(err)
	}
	backoff, err := retry.NewBackoff(5*time.Millisecond, 20*time.Millisecond, 2, 0, fixedRandom(0.5))
	if err != nil {
		clientTransport.Close()
		server.Close()
		t.Fatal(err)
	}
	mac, err := drcomd.ParseMAC("02:00:00:00:00:01")
	if err != nil {
		t.Fatal(err)
	}
	var logger Logger = discardLogger{}
	if logWriter != nil {
		logger = securelog.New(logWriter, slog.LevelInfo)
	}
	client, err := New(clientTransport, Config{
		Profile:                   drcomd.DefaultUnverifiedProfile(),
		Credentials:               Credentials{Username: "synthetic_user", Password: "synthetic-secret"},
		MAC:                       mac,
		Hostname:                  "synthetic-host",
		OSInfo:                    "Linux",
		HeartbeatInterval:         5 * time.Millisecond,
		HeartbeatFailureThreshold: 2,
		ExchangeTimeout:           25 * time.Millisecond,
		LogoutTimeout:             40 * time.Millisecond,
		SendKeep40Extra:           true,
		Backoff:                   backoff,
		Random:                    repeatingReader(0x42),
		Logger:                    logger,
	})
	if err != nil {
		clientTransport.Close()
		server.Close()
		t.Fatal(err)
	}
	return client, server
}

type fixedRandom float64

func (f fixedRandom) Float64() float64 { return float64(f) }

func runClient(t *testing.T, client *Client, ctx context.Context) <-chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- client.Run(ctx) }()
	return done
}

func waitFor(t *testing.T, condition func() bool, description string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", description)
}

func waitRun(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(2 * time.Second):
		t.Fatal("session did not exit")
		return nil
	}
}

func assertServerClean(t *testing.T, server *sessiontest.FakeServer) {
	t.Helper()
	select {
	case err := <-server.Errors():
		t.Fatalf("fake server error: %v", err)
	default:
	}
}

func TestSessionNormalFlowAndCancellation(t *testing.T) {
	var logs bytes.Buffer
	client, server := newTestClient(t, sessiontest.NormalScenario(), &logs)
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := runClient(t, client, ctx)
	waitFor(t, func() bool {
		return client.State() == StateOnline && server.Stats().SuccessfulRounds >= 1
	}, "online heartbeat")
	cancel()
	if err := waitRun(t, done); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if client.State() != StateStopped {
		t.Fatalf("state = %s", client.State())
	}
	if server.Stats().Logouts != 1 {
		t.Fatalf("logout count = %d", server.Stats().Logouts)
	}
	assertServerClean(t, server)

	logged := logs.String()
	for _, forbidden := range []string{
		"synthetic_user", "synthetic-secret", "02:00:00:00:00:01", "192.0.2.10",
	} {
		if strings.Contains(logged, forbidden) {
			t.Fatalf("session log exposed %q", forbidden)
		}
	}
}

func TestSessionLoginRejectionDoesNotRetry(t *testing.T) {
	client, server := newTestClient(t, sessiontest.LoginRejected(0x03), nil)
	defer server.Close()
	done := runClient(t, client, context.Background())
	err := waitRun(t, done)
	var sessionErr *Error
	if !errors.As(err, &sessionErr) || sessionErr.Class != retry.ClassAuthReject {
		t.Fatalf("Run() error = %v", err)
	}
	if client.State() != StateStopped {
		t.Fatalf("final state = %s", client.State())
	}
	time.Sleep(30 * time.Millisecond)
	stats := server.Stats()
	if stats.Logins != 1 || stats.Challenges != 1 {
		t.Fatalf("unexpected retry counts: %+v", stats)
	}
	assertServerClean(t, server)
}

func TestSessionIgnoresWrongSource(t *testing.T) {
	client, server := newTestClient(t, sessiontest.Scenario{WrongSourceFirst: true}, nil)
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := runClient(t, client, ctx)
	waitFor(t, func() bool { return client.State() == StateOnline }, "online state")
	cancel()
	if err := waitRun(t, done); err != nil {
		t.Fatal(err)
	}
	assertServerClean(t, server)
}

func TestNewRejectsInvalidCredentialsWithoutEchoingThem(t *testing.T) {
	server, err := sessiontest.NewFakeServer(sessiontest.NormalScenario())
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	clientTransport, err := transport.NewUDP(nil, server.Addr(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer clientTransport.Close()
	backoff, err := retry.NewBackoff(time.Millisecond, time.Second, 2, 0, fixedRandom(0.5))
	if err != nil {
		t.Fatal(err)
	}
	secret := "synthetic-secret-that-is-too-long"
	_, err = New(clientTransport, Config{
		Credentials:               Credentials{Username: "synthetic_user", Password: secret},
		HeartbeatInterval:         time.Second,
		HeartbeatFailureThreshold: 1,
		ExchangeTimeout:           time.Second,
		LogoutTimeout:             time.Second,
		Backoff:                   backoff,
	})
	var configErr *ConfigError
	if !errors.As(err, &configErr) {
		t.Fatalf("New() error = %v", err)
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatal("configuration error exposed a credential")
	}
}
