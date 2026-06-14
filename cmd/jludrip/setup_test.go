package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/2kclo3/JLUDrip/internal/config"
)

type mockSetupDetector struct {
	mu       sync.Mutex
	ifaces   []string
	ssids    map[string]string
	ok       map[string]bool
	listErr  error
	ssidErr  error
	listCall int
	ssidCall int
}

func (m *mockSetupDetector) WiFiInterfaces(context.Context) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.listCall++
	if m.listErr != nil {
		return nil, m.listErr
	}
	return append([]string(nil), m.ifaces...), nil
}

func (m *mockSetupDetector) CurrentSSID(_ context.Context, iface string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ssidCall++
	if m.ssidErr != nil {
		return "", false, m.ssidErr
	}
	return m.ssids[iface], m.ok[iface], nil
}

type mockSetupValidator struct {
	checks   int
	inspects int
	probes   int
	runs     int
	err      error
}

func (m *mockSetupValidator) CheckConfig(string) error {
	m.checks++
	return m.err
}

func (m *mockSetupValidator) InspectNet(string) error {
	m.inspects++
	return m.err
}

func (m *mockSetupValidator) ProbeFull(context.Context, string) error {
	m.probes++
	return m.err
}

func (m *mockSetupValidator) RunOnce(context.Context, string) error {
	m.runs++
	return m.err
}

type mockSetupSystem struct {
	userExists bool
	binary     bool
	created    bool
	unit       bool
	chowned    bool
	reloaded   bool
	enabled    bool
}

func (m *mockSetupSystem) UserExists(string) bool { return m.userExists }
func (m *mockSetupSystem) EnsureUser(string) error {
	m.created = true
	m.userExists = true
	return nil
}
func (m *mockSetupSystem) InstallUnit() error { m.unit = true; return nil }
func (m *mockSetupSystem) ChownConfig(string, string, string) error {
	m.chowned = true
	return nil
}
func (m *mockSetupSystem) DaemonReload() error      { m.reloaded = true; return nil }
func (m *mockSetupSystem) EnableNow() error         { m.enabled = true; return nil }
func (m *mockSetupSystem) BinaryExists(string) bool { return m.binary }

func installSetupMocks(t *testing.T, detector setupDetector, validator *mockSetupValidator, system *mockSetupSystem) {
	t.Helper()
	oldDetector := setupNetworkDetector
	oldValidation := setupValidation
	oldSystem := setupSystem
	setupNetworkDetector = detector
	setupValidation = validator
	setupSystem = system
	t.Cleanup(func() {
		setupNetworkDetector = oldDetector
		setupValidation = oldValidation
		setupSystem = oldSystem
	})
}

func TestSetupWritesLoadableConfig(t *testing.T) {
	iface := loopbackInterfaceName(t)
	detector := setupDetectorFor(t, iface, "JLU.PC", true)
	validator := &mockSetupValidator{}
	system := &mockSetupSystem{}
	installSetupMocks(t, detector, validator, system)
	path := filepath.Join(t.TempDir(), "config.toml")
	var stdout, stderr bytes.Buffer
	input := strings.NewReader("synthetic_user\nsynthetic-secret\nn\n")
	err := runSetup(context.Background(), []string{"--config", path, "--no-probe", "--no-service"}, input, &stdout, &stderr)
	if err != nil {
		t.Fatalf("setup: %v\nstdout=%s\nstderr=%s", err, stdout.String(), stderr.String())
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("generated config did not load: %v", err)
	}
	if cfg.Username != "synthetic_user" || cfg.Password != "synthetic-secret" || cfg.Interface != iface || cfg.TargetSSID != "JLU.PC" {
		t.Fatalf("unexpected generated config: %s", cfg.String())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "your_password") {
		t.Fatal("generated config contains placeholder password")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("config mode = %o", info.Mode().Perm())
	}
	if strings.Contains(stdout.String()+stderr.String(), "synthetic-secret") {
		t.Fatal("setup output exposed password")
	}
	if validator.checks != 1 || validator.inspects != 1 || validator.probes != 0 || validator.runs != 0 {
		t.Fatalf("validator calls = %+v", validator)
	}
}

func TestSetupExistingConfigRequiresForceOrConfirmation(t *testing.T) {
	iface := loopbackInterfaceName(t)
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	validator := &mockSetupValidator{}
	installSetupMocks(t, setupDetectorFor(t, iface, "JLU.PC", true), validator, &mockSetupSystem{})
	var stdout, stderr bytes.Buffer
	err := runSetup(context.Background(), []string{"--config", path, "--no-probe", "--no-service"}, strings.NewReader("\n"), &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "canceled") {
		t.Fatalf("expected cancel without overwrite, got %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "original" {
		t.Fatal("setup overwrote existing config without confirmation")
	}

	stdout.Reset()
	stderr.Reset()
	err = runSetup(context.Background(), []string{"--config", path, "--no-probe", "--no-service", "--force"}, strings.NewReader("synthetic_user\nsynthetic-secret\n"), &stdout, &stderr)
	if err != nil {
		t.Fatalf("setup --force: %v", err)
	}
	if _, err := config.Load(path); err != nil {
		t.Fatalf("force output did not load: %v", err)
	}
}

func TestSetupAutoDetectsTargetInterfaceAndRunsMockValidation(t *testing.T) {
	iface := loopbackInterfaceName(t)
	other := "synthetic-wifi1"
	detector := &mockSetupDetector{
		ifaces: []string{other, iface},
		ssids:  map[string]string{other: "PrivateNetwork", iface: "JLU.PC"},
		ok:     map[string]bool{other: true, iface: true},
	}
	validator := &mockSetupValidator{}
	installSetupMocks(t, detector, validator, &mockSetupSystem{})
	path := filepath.Join(t.TempDir(), "config.toml")
	var stdout, stderr bytes.Buffer
	input := strings.NewReader("synthetic_user\nsynthetic-secret\ny\nn\n")
	err := runSetup(context.Background(), []string{"--config", path, "--no-service"}, input, &stdout, &stderr)
	if err != nil {
		t.Fatalf("setup: %v", err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Interface != iface {
		t.Fatalf("interface = %q, want %q", cfg.Interface, iface)
	}
	if validator.probes != 1 || validator.runs != 1 {
		t.Fatalf("expected probe and run once, got %+v", validator)
	}
	if strings.Contains(stdout.String()+stderr.String(), "PrivateNetwork") {
		t.Fatal("setup exposed non-target SSID")
	}
}

func TestSetupMultipleInterfacesPromptsSelection(t *testing.T) {
	iface := loopbackInterfaceName(t)
	detector := &mockSetupDetector{
		ifaces: []string{iface, iface},
		ssids:  map[string]string{iface: "OtherNetwork"},
		ok:     map[string]bool{iface: true},
	}
	validator := &mockSetupValidator{}
	installSetupMocks(t, detector, validator, &mockSetupSystem{})
	path := filepath.Join(t.TempDir(), "config.toml")
	var stdout, stderr bytes.Buffer
	input := strings.NewReader("2\nsynthetic_user\nsynthetic-secret\n")
	err := runSetup(context.Background(), []string{"--config", path, "--no-probe", "--no-service"}, input, &stdout, &stderr)
	if err != nil {
		t.Fatalf("setup multi iface: %v", err)
	}
	output := stdout.String()
	if !strings.Contains(output, "Multiple Wi-Fi interfaces detected") {
		t.Fatalf("selection prompt missing: %s", output)
	}
	if strings.Contains(output, "OtherNetwork") || strings.Contains(output, "AnotherNetwork") {
		t.Fatal("setup exposed non-target SSID in selection")
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Interface != iface {
		t.Fatalf("interface = %q, want %q", cfg.Interface, iface)
	}
}

func TestSetupNonTargetSSIDRefusesProbeBeforeCredentials(t *testing.T) {
	iface := loopbackInterfaceName(t)
	detector := setupDetectorFor(t, iface, "PrivateNetwork", true)
	validator := &mockSetupValidator{}
	installSetupMocks(t, detector, validator, &mockSetupSystem{})
	path := filepath.Join(t.TempDir(), "config.toml")
	var stdout, stderr bytes.Buffer
	err := runSetup(context.Background(), []string{"--config", path, "--no-service"}, strings.NewReader(""), &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "connect to the target SSID") {
		t.Fatalf("setup non-target error = %v", err)
	}
	if validator.probes != 0 || validator.runs != 0 {
		t.Fatalf("non-target setup ran network validation: %+v", validator)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("non-target setup wrote config without --no-probe")
	}
	if strings.Contains(stdout.String()+stderr.String()+err.Error(), "PrivateNetwork") {
		t.Fatal("setup exposed non-target SSID")
	}
}

func TestSetupNoProbeWritesConfigOnNonTargetSSID(t *testing.T) {
	iface := loopbackInterfaceName(t)
	validator := &mockSetupValidator{}
	installSetupMocks(t, setupDetectorFor(t, iface, "PrivateNetwork", true), validator, &mockSetupSystem{})
	path := filepath.Join(t.TempDir(), "config.toml")
	var stdout, stderr bytes.Buffer
	err := runSetup(context.Background(), []string{"--config", path, "--no-probe", "--no-service"}, strings.NewReader("synthetic_user\nsynthetic-secret\n"), &stdout, &stderr)
	if err != nil {
		t.Fatalf("setup --no-probe: %v", err)
	}
	if _, err := config.Load(path); err != nil {
		t.Fatal(err)
	}
	if validator.probes != 0 || validator.runs != 0 {
		t.Fatalf("--no-probe ran network validation: %+v", validator)
	}
	if strings.Contains(stdout.String()+stderr.String(), "PrivateNetwork") {
		t.Fatal("setup exposed non-target SSID")
	}
}

func TestSetupPasswordNotInErrors(t *testing.T) {
	iface := loopbackInterfaceName(t)
	secret := "synthetic-secret"
	validator := &mockSetupValidator{err: errors.New("synthetic validation failure")}
	installSetupMocks(t, setupDetectorFor(t, iface, "JLU.PC", true), validator, &mockSetupSystem{})
	path := filepath.Join(t.TempDir(), "config.toml")
	var stdout, stderr bytes.Buffer
	err := runSetup(context.Background(), []string{"--config", path, "--no-probe", "--no-service"}, strings.NewReader("synthetic_user\n"+secret+"\n"), &stdout, &stderr)
	if err == nil {
		t.Fatal("expected validator error")
	}
	if strings.Contains(stdout.String()+stderr.String()+err.Error(), secret) {
		t.Fatal("setup exposed password in output or error")
	}
}

func TestSetupCanEnableSystemdWithMock(t *testing.T) {
	iface := loopbackInterfaceName(t)
	validator := &mockSetupValidator{}
	system := &mockSetupSystem{binary: true}
	installSetupMocks(t, setupDetectorFor(t, iface, "JLU.PC", true), validator, system)
	path := filepath.Join(t.TempDir(), "config.toml")
	var stdout, stderr bytes.Buffer
	input := strings.NewReader("synthetic_user\nsynthetic-secret\nn\n")
	err := runSetup(context.Background(), []string{"--config", path, "--no-probe", "--enable-service"}, input, &stdout, &stderr)
	if err != nil {
		t.Fatalf("setup enable service: %v", err)
	}
	if !system.created || !system.unit || !system.chowned || !system.reloaded || !system.enabled {
		t.Fatalf("system manager calls = %+v", system)
	}
	if strings.Contains(systemdUnitTemplate, "username") || strings.Contains(systemdUnitTemplate, "password") {
		t.Fatal("unit template contains credential fields")
	}
}

func TestSetupNetworkManagerUnavailableIsUnderstandable(t *testing.T) {
	validator := &mockSetupValidator{}
	installSetupMocks(t, &mockSetupDetector{listErr: errors.New("dbus unavailable")}, validator, &mockSetupSystem{})
	path := filepath.Join(t.TempDir(), "config.toml")
	var stdout, stderr bytes.Buffer
	err := runSetup(context.Background(), []string{"--config", path, "--no-probe", "--no-service"}, strings.NewReader(""), &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "NetworkManager is unavailable") {
		t.Fatalf("unexpected setup error: %v", err)
	}
}

func setupDetectorFor(t *testing.T, iface, ssid string, ok bool) *mockSetupDetector {
	t.Helper()
	return &mockSetupDetector{
		ifaces: []string{iface},
		ssids:  map[string]string{iface: ssid},
		ok:     map[string]bool{iface: ok},
	}
}
