package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/2kclo3/JLUDrip/internal/session/sessiontest"
)

type mockSSIDChecker struct {
	mu   sync.Mutex
	ssid string
	ok   bool
	err  error
}

func (m *mockSSIDChecker) CurrentSSID(context.Context, string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.ssid, m.ok, m.err
}

func (m *mockSSIDChecker) set(ssid string, ok bool, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ssid = ssid
	m.ok = ok
	m.err = err
}

func installMockSSIDChecker(t *testing.T, ssid string, ok bool) *mockSSIDChecker {
	t.Helper()
	mock := &mockSSIDChecker{ssid: ssid, ok: ok}
	oldChecker := ssidChecker
	oldPoll := runSSIDPollDelay
	oldLog := runSSIDLogInterval
	oldConfigCheck := runConfigCheckInterval
	ssidChecker = mock
	runSSIDPollDelay = 10 * time.Millisecond
	runSSIDLogInterval = 10 * time.Millisecond
	runConfigCheckInterval = 10 * time.Millisecond
	t.Cleanup(func() {
		ssidChecker = oldChecker
		runSSIDPollDelay = oldPoll
		runSSIDLogInterval = oldLog
		runConfigCheckInterval = oldConfigCheck
	})
	return mock
}

func installMockRunReloadSignal(t *testing.T) chan struct{} {
	t.Helper()
	reloads := make(chan struct{}, 4)
	old := runReloadSignal
	runReloadSignal = func(context.Context) (<-chan struct{}, func()) {
		return reloads, func() {}
	}
	t.Cleanup(func() { runReloadSignal = old })
	return reloads
}

func TestDefaultSSIDPollDelayIsFiveSeconds(t *testing.T) {
	if runSSIDPollDelay != 5*time.Second {
		t.Fatalf("runSSIDPollDelay = %s", runSSIDPollDelay)
	}
}

func TestSubcommandHelpReturnsSuccess(t *testing.T) {
	for _, args := range [][]string{
		{"setup", "--help"},
		{"setup", "-h"},
		{"run", "--help"},
		{"run", "-h"},
		{"probe", "--help"},
		{"check-config", "--help"},
		{"inspect-net", "--help"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			err := runWithContext(context.Background(), args, &stdout, &stderr)
			if err != nil {
				t.Fatalf("help returned error: %v", err)
			}
			output := stdout.String() + stderr.String()
			if !strings.Contains(output, "Usage of") {
				t.Fatalf("help output missing usage: stdout=%q stderr=%q", stdout.String(), stderr.String())
			}
			if strings.Contains(strings.ToLower(output), "error:") || strings.Contains(output, "flag: help requested") {
				t.Fatalf("help output looked like an error: %s", output)
			}
		})
	}
}

func TestInvalidSubcommandFlagStillReturnsError(t *testing.T) {
	var stdout, stderr bytes.Buffer
	err := runWithContext(context.Background(), []string{"run", "--definitely-invalid"}, &stdout, &stderr)
	if err == nil {
		t.Fatal("invalid flag succeeded")
	}
	output := stdout.String() + stderr.String() + err.Error()
	if !strings.Contains(output, "flag provided but not defined") {
		t.Fatalf("invalid flag output did not include flag error: %s", output)
	}
}

func TestProbeRefusesRealNetworkWithoutConfirmationBeforeNetworkInspection(t *testing.T) {
	var stdout, stderr bytes.Buffer
	err := run([]string{"probe", "--config", "../../testdata/configs/valid.toml"}, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "--confirm-real-network") {
		t.Fatalf("run() error = %v", err)
	}
	if stdout.Len() != 0 {
		t.Fatalf("unexpected output: %s", stdout.String())
	}
}

func TestRunOnceCompletesHeartbeatAndLogout(t *testing.T) {
	installMockSSIDChecker(t, "JLU.PC", true)
	server, path := runTestConfig(t, sessiontest.NormalScenario())
	var stdout, stderr bytes.Buffer
	if err := runWithContext(context.Background(), []string{"run", "--config", path, "--once"}, &stdout, &stderr); err != nil {
		t.Fatalf("run --once: %v", err)
	}
	stats := server.Stats()
	if stats.Logins != 1 || stats.SuccessfulRounds != 1 || stats.Logouts != 1 {
		t.Fatalf("stats = %+v", stats)
	}
	assertRunLogRedacted(t, stdout.String())
	if strings.Contains(stdout.String(), "heartbeat ok") {
		t.Fatalf("heartbeat summaries should be opt-in: %s", stdout.String())
	}
}

func TestRunOnceLogHeartbeats(t *testing.T) {
	installMockSSIDChecker(t, "JLU.PC", true)
	server, path := runTestConfig(t, sessiontest.NormalScenario())
	var stdout, stderr bytes.Buffer
	if err := runWithContext(context.Background(), []string{"run", "--config", path, "--once", "--log-heartbeats", "--heartbeat-log-every", "1"}, &stdout, &stderr); err != nil {
		t.Fatalf("run --once --log-heartbeats: %v", err)
	}
	if stats := server.Stats(); stats.SuccessfulRounds != 1 || stats.Logouts != 1 {
		t.Fatalf("stats = %+v", stats)
	}
	output := stdout.String()
	for _, required := range []string{"heartbeat summary", "round=1", "successful=1", "failed=0", "keep40_extra_count=1", "last_duration_ms=", "summary_interval=1"} {
		if !strings.Contains(output, required) {
			t.Fatalf("heartbeat log missing %q: %s", required, output)
		}
	}
	assertRunLogRedacted(t, output)
	assertHeartbeatLogRedacted(t, output)
}

func TestRunLogHeartbeatsDefaultSuppressesSuccessBefore100(t *testing.T) {
	installMockSSIDChecker(t, "JLU.PC", true)
	server, path := runTestConfig(t, sessiontest.NormalScenario())
	var stdout, stderr bytes.Buffer
	if err := runWithContext(context.Background(), []string{"run", "--config", path, "--once", "--log-heartbeats"}, &stdout, &stderr); err != nil {
		t.Fatalf("run --once --log-heartbeats: %v", err)
	}
	if stats := server.Stats(); stats.SuccessfulRounds != 1 {
		t.Fatalf("stats = %+v", stats)
	}
	if strings.Contains(stdout.String(), "heartbeat summary") || strings.Contains(stdout.String(), "heartbeat ok") {
		t.Fatalf("default heartbeat log cadence was too noisy: %s", stdout.String())
	}
}

func TestRunRejectsInvalidHeartbeatLogEvery(t *testing.T) {
	var stdout, stderr bytes.Buffer
	err := runWithContext(context.Background(), []string{"run", "--config", "unused.toml", "--heartbeat-log-every", "0"}, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "--heartbeat-log-every must be at least 1") {
		t.Fatalf("unexpected error = %v", err)
	}
}

func TestRunJSONLogHeartbeats(t *testing.T) {
	installMockSSIDChecker(t, "JLU.PC", true)
	_, path := runTestConfig(t, sessiontest.NormalScenario())
	var stdout, stderr bytes.Buffer
	if err := runWithContext(context.Background(), []string{"run", "--config", path, "--once", "--json-log", "--log-heartbeats", "--heartbeat-log-every", "1"}, &stdout, &stderr); err != nil {
		t.Fatalf("run json heartbeat: %v", err)
	}
	output := stdout.String()
	for _, required := range []string{`"msg":"heartbeat summary"`, `"round":1`, `"successful":1`, `"failed":0`, `"keep40_extra_count":1`, `"last_duration_ms":`, `"summary_interval":1`} {
		if !strings.Contains(output, required) {
			t.Fatalf("json heartbeat log missing %q: %s", required, output)
		}
	}
	assertRunLogRedacted(t, output)
	assertHeartbeatLogRedacted(t, output)
}

func TestInspectNetLabelsAddressesAsRedacted(t *testing.T) {
	installMockSSIDChecker(t, "PrivateNetwork", true)
	_, path := runTestConfig(t, sessiontest.NormalScenario())
	var stdout, stderr bytes.Buffer
	if err := runWithContext(context.Background(), []string{"inspect-net", "--config", path}, &stdout, &stderr); err != nil {
		t.Fatalf("inspect-net: %v", err)
	}
	output := stdout.String()
	if !strings.Contains(output, "bind_ip_redacted=") || !strings.Contains(output, "mac_redacted=") {
		t.Fatalf("ambiguous inspect output: %s", output)
	}
	if !strings.Contains(output, "target_ssid=JLU.PC") || !strings.Contains(output, "ssid_match=false") || !strings.Contains(output, "current_ssid_redacted=<not-target>") {
		t.Fatalf("inspect output lacks SSID gating state: %s", output)
	}
	if strings.Contains(output, "127.0.0.1") || strings.Contains(output, "02:00:00:00:00:01") || strings.Contains(output, "PrivateNetwork") {
		t.Fatalf("inspect output exposed complete network identity: %s", output)
	}
}

func TestRunCancellationPerformsBoundedLogout(t *testing.T) {
	installMockSSIDChecker(t, "JLU.PC", true)
	server, path := runTestConfig(t, sessiontest.NormalScenario())
	ctx, cancel := context.WithCancel(context.Background())
	var stdout, stderr bytes.Buffer
	done := make(chan error, 1)
	go func() {
		done <- runWithContext(ctx, []string{"run", "--config", path, "--json-log"}, &stdout, &stderr)
	}()
	waitDeadline := time.Now().Add(2 * time.Second)
	for server.Stats().SuccessfulRounds < 1 && time.Now().Before(waitDeadline) {
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run cancellation: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("run did not exit after cancellation")
	}
	if server.Stats().Logouts != 1 {
		t.Fatalf("logout count = %d", server.Stats().Logouts)
	}
	assertRunLogRedacted(t, stdout.String())
}

func TestRunCredentialRejectionUsesLowFrequencyRetry(t *testing.T) {
	installMockSSIDChecker(t, "JLU.PC", true)
	server, path := runTestConfig(t, sessiontest.LoginRejected(0x03))
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	var stdout, stderr bytes.Buffer
	if err := runWithContext(ctx, []string{"run", "--config", path}, &stdout, &stderr); err != nil {
		t.Fatalf("run rejection: %v", err)
	}
	stats := server.Stats()
	if stats.Logins != 1 || stats.Challenges != 1 {
		t.Fatalf("credential rejection retried too quickly: %+v", stats)
	}
	if !strings.Contains(stdout.String(), "waiting_for_valid_credentials") || !strings.Contains(stdout.String(), "auth_reject") {
		t.Fatalf("missing credential wait log: %s", stdout.String())
	}
	assertRunLogRedacted(t, stdout.String())
}

func TestRunHeartbeatFailureLogsWithoutDebugSuccessLogging(t *testing.T) {
	installMockSSIDChecker(t, "JLU.PC", true)
	server, path := runTestConfig(t, sessiontest.HeartbeatFailures(0, 1))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var stdout, stderr bytes.Buffer
	done := make(chan error, 1)
	go func() {
		done <- runWithContext(ctx, []string{"run", "--config", path}, &stdout, &stderr)
	}()
	waitDeadline := time.Now().Add(5 * time.Second)
	for server.Stats().Keep38 < 1 && time.Now().Before(waitDeadline) {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(3500 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run heartbeat failure: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("run did not stop")
	}
	output := stdout.String()
	for _, required := range []string{"heartbeat failed", "attempt=1", "successful_round=0", "error_class=timeout", "consecutive_failures=1", "next_action=retry"} {
		if !strings.Contains(output, required) {
			t.Fatalf("missing heartbeat failure field %q: %s", required, output)
		}
	}
	if strings.Contains(output, "heartbeat summary") || strings.Contains(output, "heartbeat ok") {
		t.Fatalf("success heartbeat log should not be enabled: %s", output)
	}
	assertRunLogRedacted(t, output)
}

func TestRunJSONHeartbeatFailureFields(t *testing.T) {
	installMockSSIDChecker(t, "JLU.PC", true)
	server, path := runTestConfig(t, sessiontest.HeartbeatFailures(0, 1))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var stdout, stderr bytes.Buffer
	done := make(chan error, 1)
	go func() {
		done <- runWithContext(ctx, []string{"run", "--config", path, "--json-log"}, &stdout, &stderr)
	}()
	waitDeadline := time.Now().Add(5 * time.Second)
	for server.Stats().Keep38 < 1 && time.Now().Before(waitDeadline) {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(3500 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run json heartbeat failure: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("run did not stop")
	}
	output := stdout.String()
	for _, required := range []string{`"msg":"heartbeat failed"`, `"attempt":1`, `"successful_round":0`, `"error_class":"timeout"`, `"consecutive_failures":1`, `"next_action":"retry"`} {
		if !strings.Contains(output, required) {
			t.Fatalf("missing JSON heartbeat failure field %q: %s", required, output)
		}
	}
	assertRunLogRedacted(t, output)
}

func TestRunAuthRejectWaitsForConfigChangeBeforeRetry(t *testing.T) {
	installMockSSIDChecker(t, "JLU.PC", true)
	rejecting, path := runTestConfig(t, sessiontest.LoginRejected(0x03))
	normal, _ := sessiontest.NewFakeServer(sessiontest.NormalScenario())
	t.Cleanup(func() { _ = normal.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var stdout, stderr bytes.Buffer
	done := make(chan error, 1)
	go func() {
		done <- runWithContext(ctx, []string{"run", "--config", path}, &stdout, &stderr)
	}()
	waitDeadline := time.Now().Add(2 * time.Second)
	for rejecting.Stats().Logins < 1 && time.Now().Before(waitDeadline) {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(40 * time.Millisecond)
	if stats := rejecting.Stats(); stats.Logins != 1 {
		t.Fatalf("auth reject retried before config changed: %+v", stats)
	}
	replaceConfigPort(t, path, rejecting.Addr().Port, normal.Addr().Port)
	waitDeadline = time.Now().Add(2 * time.Second)
	for normal.Stats().SuccessfulRounds < 1 && time.Now().Before(waitDeadline) {
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run reload after auth reject: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("run did not stop")
	}
	if stats := normal.Stats(); stats.Logins != 1 || stats.SuccessfulRounds < 1 {
		t.Fatalf("normal server stats = %+v", stats)
	}
	output := stdout.String()
	for _, required := range []string{"waiting_for_valid_credentials", "config changed; reloading", "config reloaded", "reauthenticating"} {
		if !strings.Contains(output, required) {
			t.Fatalf("missing %q in output: %s", required, output)
		}
	}
	assertRunLogRedacted(t, output)
}

func TestRunReloadSignalReloadsConfiguration(t *testing.T) {
	installMockSSIDChecker(t, "JLU.PC", true)
	reloads := installMockRunReloadSignal(t)
	first, path := runTestConfig(t, sessiontest.NormalScenario())
	second, _ := sessiontest.NewFakeServer(sessiontest.NormalScenario())
	t.Cleanup(func() { _ = second.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var stdout, stderr bytes.Buffer
	done := make(chan error, 1)
	go func() {
		done <- runWithContext(ctx, []string{"run", "--config", path}, &stdout, &stderr)
	}()
	waitDeadline := time.Now().Add(2 * time.Second)
	for first.Stats().SuccessfulRounds < 1 && time.Now().Before(waitDeadline) {
		time.Sleep(time.Millisecond)
	}
	replaceConfigPort(t, path, first.Addr().Port, second.Addr().Port)
	reloads <- struct{}{}
	waitDeadline = time.Now().Add(2 * time.Second)
	for second.Stats().SuccessfulRounds < 1 && time.Now().Before(waitDeadline) {
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run SIGHUP reload: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("run did not stop")
	}
	if first.Stats().Logouts < 1 {
		t.Fatalf("old session did not logout before reload: %+v", first.Stats())
	}
	if second.Stats().Logins != 1 {
		t.Fatalf("new config was not used: %+v", second.Stats())
	}
	if !strings.Contains(stdout.String(), "config_reloaded") {
		t.Fatalf("missing reload log: %s", stdout.String())
	}
}

func TestRunWaitsOnNonTargetSSIDWithoutSendingPackets(t *testing.T) {
	installMockSSIDChecker(t, "PrivateNetwork", true)
	server, path := runTestConfig(t, sessiontest.NormalScenario())
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	var stdout, stderr bytes.Buffer
	if err := runWithContext(ctx, []string{"run", "--config", path}, &stdout, &stderr); err != nil {
		t.Fatalf("run non-target SSID: %v", err)
	}
	if stats := server.Stats(); stats.Challenges != 0 || stats.Logins != 0 {
		t.Fatalf("sent authentication packets while SSID mismatched: %+v", stats)
	}
	output := stdout.String()
	if !strings.Contains(output, "waiting_for_target_ssid") {
		t.Fatalf("missing waiting state log: %s", output)
	}
	if strings.Contains(output, "PrivateNetwork") || strings.Contains(output, "heartbeat ok") || strings.Contains(output, "heartbeat failed") {
		t.Fatalf("log exposed non-target SSID: %s", output)
	}
}

func TestRunStartsAfterSwitchingToTargetSSID(t *testing.T) {
	mock := installMockSSIDChecker(t, "PrivateNetwork", true)
	server, path := runTestConfig(t, sessiontest.NormalScenario())
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var stdout, stderr bytes.Buffer
	done := make(chan error, 1)
	go func() {
		done <- runWithContext(ctx, []string{"run", "--config", path, "--once"}, &stdout, &stderr)
	}()
	time.Sleep(40 * time.Millisecond)
	mock.set("JLU.PC", true, nil)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run after SSID switch: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("run did not authenticate after SSID switched to target")
	}
	if stats := server.Stats(); stats.Logins != 1 || stats.SuccessfulRounds != 1 {
		t.Fatalf("stats = %+v", stats)
	}
	if strings.Contains(stdout.String(), "PrivateNetwork") {
		t.Fatalf("log exposed non-target SSID: %s", stdout.String())
	}
}

func TestRunStopsSessionWhenSSIDLeavesTarget(t *testing.T) {
	mock := installMockSSIDChecker(t, "JLU.PC", true)
	server, path := runTestConfig(t, sessiontest.NormalScenario())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var stdout, stderr bytes.Buffer
	done := make(chan error, 1)
	go func() {
		done <- runWithContext(ctx, []string{"run", "--config", path}, &stdout, &stderr)
	}()
	waitDeadline := time.Now().Add(2 * time.Second)
	for server.Stats().SuccessfulRounds < 1 && time.Now().Before(waitDeadline) {
		time.Sleep(time.Millisecond)
	}
	mock.set("PrivateNetwork", true, nil)
	waitDeadline = time.Now().Add(2 * time.Second)
	for server.Stats().Logouts < 1 && time.Now().Before(waitDeadline) {
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run after SSID loss: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("run did not exit after cancellation")
	}
	if server.Stats().Logouts != 1 {
		t.Fatalf("logout count = %d", server.Stats().Logouts)
	}
	if strings.Contains(stdout.String(), "PrivateNetwork") {
		t.Fatalf("log exposed non-target SSID: %s", stdout.String())
	}
}

func TestRunConservativelyWaitsWhenSSIDUnknown(t *testing.T) {
	installMockSSIDChecker(t, "", false)
	server, path := runTestConfig(t, sessiontest.NormalScenario())
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	var stdout, stderr bytes.Buffer
	if err := runWithContext(ctx, []string{"run", "--config", path}, &stdout, &stderr); err != nil {
		t.Fatalf("run unknown SSID: %v", err)
	}
	if stats := server.Stats(); stats.Challenges != 0 || stats.Logins != 0 {
		t.Fatalf("sent authentication packets while SSID unknown: %+v", stats)
	}
	if !strings.Contains(stdout.String(), "ssid_unknown") {
		t.Fatalf("missing ssid_unknown log: %s", stdout.String())
	}
}

func TestRunConservativelyWaitsWhenSSIDCheckerFails(t *testing.T) {
	mock := installMockSSIDChecker(t, "", false)
	mock.set("", false, errors.New("network manager unavailable"))
	server, path := runTestConfig(t, sessiontest.NormalScenario())
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	var stdout, stderr bytes.Buffer
	if err := runWithContext(ctx, []string{"run", "--config", path}, &stdout, &stderr); err != nil {
		t.Fatalf("run SSID checker failure: %v", err)
	}
	if stats := server.Stats(); stats.Challenges != 0 || stats.Logins != 0 {
		t.Fatalf("sent authentication packets while SSID checker failed: %+v", stats)
	}
	if !strings.Contains(stdout.String(), "ssid_unknown") || strings.Contains(stdout.String(), "network manager unavailable") {
		t.Fatalf("unexpected checker failure log: %s", stdout.String())
	}
}

func TestProbeRejectsNonTargetSSIDWithoutSendingPackets(t *testing.T) {
	installMockSSIDChecker(t, "PrivateNetwork", true)
	server, path := runTestConfig(t, sessiontest.NormalScenario())
	var stdout, stderr bytes.Buffer
	err := runWithContext(context.Background(), []string{"probe", "--config", path, "--confirm-real-network", "--stage", "challenge"}, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "does not match target_ssid") {
		t.Fatalf("probe mismatch error = %v", err)
	}
	if stats := server.Stats(); stats.Challenges != 0 {
		t.Fatalf("probe sent packets while SSID mismatched: %+v", stats)
	}
	if strings.Contains(err.Error()+stdout.String()+stderr.String(), "PrivateNetwork") {
		t.Fatal("probe exposed non-target SSID")
	}
}

func runTestConfig(t *testing.T, scenario sessiontest.Scenario) (*sessiontest.FakeServer, string) {
	t.Helper()
	server, err := sessiontest.NewFakeServer(scenario)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	interfaceName := loopbackInterfaceName(t)
	document := fmt.Sprintf(`server = "127.0.0.1"
port = %d
username = "synthetic_user"
password = "synthetic-secret"
interface = %q
target_ssid = "JLU.PC"
bind_ip = "127.0.0.1"
mac = "02:00:00:00:00:01"
hostname = "synthetic-host"
os_info = "Linux"
heartbeat_interval = "10s"

[reconnect]
initial_delay = "100ms"
max_delay = "1s"
multiplier = 2.0
jitter = 0.0

[profile]
name = "jlu-current-validated"
challenge_version = "0x6a"
auth_version = "0x6a00"
adapter_num = "0x05"
control_check = "0x20"
ip_dog = "0x01"
initial_keepalive_version = "0xdc02"
bind_local_port = false
local_port = 0
`, server.Addr().Port, interfaceName)
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(document), 0o600); err != nil {
		t.Fatal(err)
	}
	return server, path
}

func replaceConfigPort(t *testing.T, path string, oldPort, newPort int) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	oldLine := fmt.Sprintf("port = %d", oldPort)
	newLine := fmt.Sprintf("port = %d", newPort)
	updated := strings.Replace(string(data), oldLine, newLine, 1)
	if updated == string(data) {
		t.Fatalf("did not find %q in config", oldLine)
	}
	if err := os.WriteFile(path, []byte(updated), 0o600); err != nil {
		t.Fatal(err)
	}
}

func loopbackInterfaceName(t *testing.T) string {
	t.Helper()
	interfaces, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	for _, iface := range interfaces {
		if iface.Flags&net.FlagLoopback == 0 {
			continue
		}
		addresses, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, address := range addresses {
			ip, _, err := net.ParseCIDR(address.String())
			if err == nil && ip.Equal(net.IPv4(127, 0, 0, 1)) {
				return iface.Name
			}
		}
	}
	t.Fatal("no IPv4 loopback interface")
	return ""
}

func assertRunLogRedacted(t *testing.T, output string) {
	t.Helper()
	for _, forbidden := range []string{"synthetic_user", "synthetic-secret", "02:00:00:00:00:01", "127.0.0.1"} {
		if strings.Contains(output, forbidden) {
			t.Fatalf("run log contains %q: %s", forbidden, output)
		}
	}
}

func assertHeartbeatLogRedacted(t *testing.T, output string) {
	t.Helper()
	lower := strings.ToLower(output)
	for _, forbidden := range []string{
		"salt", "md5a", "tail1", "tail2", "raw packet", "raw_packet",
		"packet hex", "packet_hex", "privateNetwork",
	} {
		if strings.Contains(lower, strings.ToLower(forbidden)) {
			t.Fatalf("heartbeat log contains %q: %s", forbidden, output)
		}
	}
}

func TestCheckConfigAcceptsPublishedExample(t *testing.T) {
	var stdout, stderr bytes.Buffer
	err := run([]string{"check-config", "--config", "../../configs/config.example.toml"}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("run(check-config): %v", err)
	}
	if !strings.Contains(stdout.String(), "configuration valid") {
		t.Fatalf("unexpected output: %s", stdout.String())
	}
}
