package probe

import (
	"bytes"
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/2kclo3/JLUDrip/internal/config"
	"github.com/2kclo3/JLUDrip/internal/protocol/drcomd"
	"github.com/2kclo3/JLUDrip/internal/retry"
	"github.com/2kclo3/JLUDrip/internal/session/sessiontest"
	"github.com/2kclo3/JLUDrip/internal/transport"
)

func TestSafetyRequiresConfirmationForNonLoopback(t *testing.T) {
	cfg := testConfig()
	cfg.Server = "auth.example.invalid"
	options := testOptions(StageChallenge, 3)
	err := ValidateSafety(cfg, options, net.IPv4(192, 0, 2, 1))
	if err == nil || !strings.Contains(err.Error(), "--confirm-real-network") {
		t.Fatalf("ValidateSafety() error = %v", err)
	}
	if RequiresConfirmation("localhost") || RequiresConfirmation("127.0.0.1") {
		t.Fatal("loopback server unexpectedly requires confirmation")
	}
}

func TestSafetyHardLimits(t *testing.T) {
	tests := []struct {
		name   string
		change func(*Options, *config.Config)
	}{
		{"requests", func(options *Options, _ *config.Config) { options.MaxRequests = MaxRequestsHardLimit + 1 }},
		{"timeout", func(options *Options, _ *config.Config) { options.TotalTimeout = MaxTotalTimeout + time.Second }},
		{"heartbeat rounds", func(options *Options, _ *config.Config) { options.HeartbeatRounds = MaxHeartbeatRounds + 1 }},
		{"missing password", func(options *Options, cfg *config.Config) {
			options.Stage = StageLogin
			options.MaxRequests = 4
			cfg.Password = ""
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cfg := testConfig()
			options := testOptions(StageChallenge, 3)
			test.change(&options, &cfg)
			if err := ValidateSafety(cfg, options, net.IPv4(127, 0, 0, 1)); err == nil {
				t.Fatal("unsafe options accepted")
			}
		})
	}
}

func TestProbeChallengeSuccess(t *testing.T) {
	result, server, err := runScenario(t, sessiontest.NormalScenario(), testOptions(StageChallenge, 3))
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if result.FinalState != "probe_success" || !result.Challenge.Success || result.RequestCount != 1 {
		t.Fatalf("result = %+v", result)
	}
	if stats := server.Stats(); stats.Challenges != 1 || stats.Logins != 0 {
		t.Fatalf("stats = %+v", stats)
	}
}

func TestProbeLoginSuccessAndLogout(t *testing.T) {
	result, server, err := runScenario(t, sessiontest.NormalScenario(), testOptions(StageLogin, 4))
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if !result.Login.Success || !result.Logout.Success || result.RequestCount != 4 {
		t.Fatalf("result = %+v", result)
	}
	if stats := server.Stats(); stats.Logins != 1 || stats.Logouts != 1 {
		t.Fatalf("stats = %+v", stats)
	}
}

func TestProbeFullSuccess(t *testing.T) {
	result, server, err := runScenario(t, sessiontest.NormalScenario(), testOptions(StageFull, 8))
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if !result.Keep38.Success || !result.Keep40Extra.Success || !result.Keep40Type1.Success || !result.Keep40Type3.Success || !result.Logout.Success {
		t.Fatalf("result = %+v", result)
	}
	if result.RequestCount != 8 {
		t.Fatalf("RequestCount = %d", result.RequestCount)
	}
	if result.ProfileStatus != "validated_on_current_environment" {
		t.Fatal("probe result did not report the current-environment validation status")
	}
	if result.Keep40Type3.PacketType != "0x07" || result.Keep40Type3.KeepAliveType != "0x04" {
		t.Fatalf("keep40 type3 metadata = %+v", result.Keep40Type3)
	}
	stats := server.Stats()
	if stats.SuccessfulRounds != 1 || stats.Logouts != 1 {
		t.Fatalf("stats = %+v", stats)
	}
}

func TestModifiedProfileReturnsToUnverified(t *testing.T) {
	cfg := testConfig()
	cfg.Profile.AdapterNum = "0x03"
	profile, err := ProfileFromConfig(cfg.Profile)
	if err != nil {
		t.Fatal(err)
	}
	if profile.Verified {
		t.Fatal("modified profile was marked as validated")
	}
}

func TestProbeResultKeepsRealBindIPInternalAndLabelsRedactedOutput(t *testing.T) {
	input := Input{
		Config:     testConfig(),
		Profile:    drcomd.Profile{Name: "test", Verified: true},
		Options:    testOptions(StageChallenge, 1),
		ResolvedIP: net.IPv4(10, 100, 8, 9),
		BindIP:     net.IPv4(10, 67, 18, 6),
		MAC:        net.HardwareAddr{0x02, 0, 0, 0, 0, 1},
		Now:        time.Now,
	}
	result := newResult(input)
	if !input.BindIP.Equal(net.IPv4(10, 67, 18, 6)) {
		t.Fatalf("internal bind IP changed: %s", input.BindIP)
	}
	if result.BindIPRedacted != "10.67.0.0/16" || result.ServerResolvedRedacted != "10.100.0.0/16" {
		t.Fatalf("redacted addresses = bind %q server %q", result.BindIPRedacted, result.ServerResolvedRedacted)
	}
	var output bytes.Buffer
	if err := result.WriteJSON(&output); err != nil {
		t.Fatal(err)
	}
	text := output.String()
	if strings.Contains(text, "10.67.18.6") || strings.Contains(text, `"bind_ip"`) || strings.Contains(text, `"server_resolved"`) {
		t.Fatalf("ambiguous or complete address in output: %s", text)
	}
}

func TestProbeChallengeTimeoutStopsAtRequestLimit(t *testing.T) {
	options := testOptions(StageChallenge, 3)
	options.IOTimeout = 20 * time.Millisecond
	options.TotalTimeout = time.Second
	result, server, err := runScenario(t, sessiontest.ChallengeTimeouts(10), options)
	if err == nil || result.FinalErrorClass != string(retry.ClassTransient) {
		t.Fatalf("Run() = class %q, error %v", result.FinalErrorClass, err)
	}
	if result.RequestCount != 3 || server.Stats().Challenges != 3 {
		t.Fatalf("requests=%d timed_out=%t challenge=%+v stats=%+v", result.RequestCount, result.TimedOut, result.Challenge, server.Stats())
	}
}

func TestProbeLoginRejectionDoesNotRetry(t *testing.T) {
	options := testOptions(StageLogin, 10)
	result, server, err := runScenario(t, sessiontest.LoginRejected(0x03), options)
	if err == nil || result.FinalErrorClass != string(retry.ClassCredential) {
		t.Fatalf("Run() = class %q, error %v", result.FinalErrorClass, err)
	}
	if stats := server.Stats(); stats.Logins != 1 || stats.Logouts != 0 {
		t.Fatalf("stats = %+v", stats)
	}
}

func TestProbeBestEffortLogoutIsBounded(t *testing.T) {
	options := testOptions(StageLogin, 4)
	options.IOTimeout = 20 * time.Millisecond
	result, _, err := runScenario(t, sessiontest.Scenario{DropLogoutResponse: true}, options)
	if err != nil || result.FinalState != "probe_success" {
		t.Fatalf("Run() = state %q, error %v", result.FinalState, err)
	}
	if !result.Logout.Attempted || result.Logout.Success {
		t.Fatalf("logout = %+v", result.Logout)
	}
}

func TestProbeOutputIsRedacted(t *testing.T) {
	result, _, err := runScenario(t, sessiontest.NormalScenario(), testOptions(StageFull, 8))
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	for name, write := range map[string]func(*bytes.Buffer) error{
		"json":  func(buffer *bytes.Buffer) error { return result.WriteJSON(buffer) },
		"human": func(buffer *bytes.Buffer) error { return result.WriteHuman(buffer) },
	} {
		t.Run(name, func(t *testing.T) {
			var output bytes.Buffer
			if err := write(&output); err != nil {
				t.Fatal(err)
			}
			lower := strings.ToLower(output.String())
			for _, forbidden := range []string{
				"synthetic-user", "test-pass", "02:00:00:00:00:01",
				"127.0.0.1", "192.0.2.10", "salt", "tail", "md5a",
				"raw_packet", "packet_hex", "raw_response",
			} {
				if strings.Contains(lower, forbidden) {
					t.Fatalf("output contains forbidden value %q: %s", forbidden, output.String())
				}
			}
		})
	}
}

func runScenario(t *testing.T, scenario sessiontest.Scenario, options Options) (Result, *sessiontest.FakeServer, error) {
	t.Helper()
	server, err := sessiontest.NewFakeServer(scenario)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	udp, err := transport.NewUDP(
		&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0},
		server.Addr(),
		options.IOTimeout,
	)
	if err != nil {
		t.Fatal(err)
	}
	cfg := testConfig()
	cfg.Port = server.Addr().Port
	profile, err := ProfileFromConfig(cfg.Profile)
	if err != nil {
		t.Fatal(err)
	}
	result, runErr := Run(context.Background(), Input{
		Config:     cfg,
		Profile:    profile,
		Options:    options,
		Transport:  udp,
		ResolvedIP: net.IPv4(127, 0, 0, 1),
		BindIP:     net.IPv4(127, 0, 0, 1),
		MAC:        net.HardwareAddr{0x02, 0x00, 0x00, 0x00, 0x00, 0x01},
		Random:     bytes.NewReader(make([]byte, 64)),
	})
	var probeErr *Error
	if runErr != nil && !errors.As(runErr, &probeErr) {
		t.Fatalf("unexpected error type %T: %v", runErr, runErr)
	}
	return result, server, runErr
}

func testConfig() config.Config {
	cfg := config.Default()
	cfg.Server = "localhost"
	cfg.Username = "synthetic-user"
	cfg.Password = "test-pass"
	cfg.Interface = "test-loopback"
	cfg.BindIP = "127.0.0.1"
	cfg.MAC = "02:00:00:00:00:01"
	cfg.Hostname = "synthetic-host"
	cfg.OSInfo = "Linux"
	cfg.Reconnect.InitialDelay = config.Duration(100 * time.Millisecond)
	return cfg
}

func testOptions(stage Stage, requests int) Options {
	options := DefaultOptions()
	options.Stage = stage
	options.MaxRequests = requests
	options.IOTimeout = 100 * time.Millisecond
	options.TotalTimeout = 2 * time.Second
	return options
}
