package main

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/2kclo3/JLUDrip/internal/session/sessiontest"
)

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
}

func TestInspectNetLabelsAddressesAsRedacted(t *testing.T) {
	_, path := runTestConfig(t, sessiontest.NormalScenario())
	var stdout, stderr bytes.Buffer
	if err := runWithContext(context.Background(), []string{"inspect-net", "--config", path}, &stdout, &stderr); err != nil {
		t.Fatalf("inspect-net: %v", err)
	}
	output := stdout.String()
	if !strings.Contains(output, "bind_ip_redacted=") || !strings.Contains(output, "mac_redacted=") {
		t.Fatalf("ambiguous inspect output: %s", output)
	}
	if strings.Contains(output, "127.0.0.1") || strings.Contains(output, "02:00:00:00:00:01") {
		t.Fatalf("inspect output exposed complete network identity: %s", output)
	}
}

func TestRunCancellationPerformsBoundedLogout(t *testing.T) {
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
	assertRunLogRedacted(t, stdout.String())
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
