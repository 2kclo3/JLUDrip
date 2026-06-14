package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"
	"golang.org/x/term"

	"github.com/2kclo3/JLUDrip/internal/config"
	"github.com/2kclo3/JLUDrip/internal/netinfo"
	"github.com/2kclo3/JLUDrip/internal/netstate"
	"github.com/2kclo3/JLUDrip/internal/netstate/networkmanager"
	"github.com/2kclo3/JLUDrip/internal/probe"
	"github.com/2kclo3/JLUDrip/internal/retry"
	"github.com/2kclo3/JLUDrip/internal/session"
)

const defaultSetupConfigPath = "/etc/jludrip/config.toml"

type setupDetector interface {
	netstate.SSIDChecker
	WiFiInterfaces(ctx context.Context) ([]string, error)
}

type setupSystemManager interface {
	UserExists(name string) bool
	EnsureUser(name string) error
	InstallUnit() error
	ChownConfig(path, userName, groupName string) error
	DaemonReload() error
	EnableNow() error
	ServiceActive() bool
	ReloadService() error
	BinaryExists(path string) bool
}

type setupValidator interface {
	CheckConfig(path string) error
	InspectNet(path string) error
	ProbeFull(ctx context.Context, path string) error
	RunOnce(ctx context.Context, path string) error
}

var (
	setupNetworkDetector setupDetector      = networkmanager.New()
	setupSystem          setupSystemManager = realSetupSystem{}
	setupValidation      setupValidator     = realSetupValidator{}
)

type setupOptions struct {
	ConfigPath        string
	NoProbe           bool
	NoService         bool
	EnableService     bool
	TargetSSID        string
	Interface         string
	Force             bool
	UpdateCredentials bool
	ReloadService     bool
}

type setupPlan struct {
	Interface     string
	SSIDKnown     bool
	SSIDMatches   bool
	CurrentSSIDUI string
}

func runSetup(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	set := flag.NewFlagSet("setup", flag.ContinueOnError)
	set.SetOutput(stderr)
	options := setupOptions{}
	set.StringVar(&options.ConfigPath, "config", defaultSetupConfigPath, "path to write TOML configuration")
	set.BoolVar(&options.NoProbe, "no-probe", false, "write and validate config without controlled network probe")
	set.BoolVar(&options.NoService, "no-service", false, "do not offer to enable the systemd service")
	set.BoolVar(&options.EnableService, "enable-service", false, "enable and start the systemd service without prompting")
	set.StringVar(&options.TargetSSID, "target-ssid", config.DefaultTargetSSID, "target campus Wi-Fi SSID")
	set.StringVar(&options.Interface, "interface", "", "explicit Wi-Fi interface")
	set.BoolVar(&options.Force, "force", false, "overwrite an existing config after confirmation bypass")
	set.BoolVar(&options.UpdateCredentials, "update-credentials", false, "update only username and password in an existing config")
	set.BoolVar(&options.ReloadService, "reload-service", false, "reload the running systemd service after updating credentials")
	if err := set.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if set.NArg() != 0 {
		return errors.New("unexpected positional arguments")
	}
	if options.NoService && options.EnableService {
		return errors.New("--no-service and --enable-service cannot be combined")
	}
	if options.UpdateCredentials && options.EnableService {
		return errors.New("--update-credentials and --enable-service cannot be combined")
	}
	if err := validateSetupTargetSSID(options.TargetSSID); err != nil {
		return err
	}
	runner := setupRunner{
		in:        bufio.NewReader(stdin),
		stdin:     stdin,
		stdout:    stdout,
		stderr:    stderr,
		detector:  setupNetworkDetector,
		system:    setupSystem,
		validator: setupValidation,
	}
	return runner.run(ctx, options)
}

type setupRunner struct {
	in        *bufio.Reader
	stdin     io.Reader
	stdout    io.Writer
	stderr    io.Writer
	detector  setupDetector
	system    setupSystemManager
	validator setupValidator
}

func (r setupRunner) run(ctx context.Context, options setupOptions) error {
	fmt.Fprintln(r.stdout, "JLUDrip setup")
	fmt.Fprintln(r.stdout)
	if options.UpdateCredentials {
		return r.updateCredentials(ctx, options)
	}
	plan, err := r.detect(ctx, options)
	if err != nil {
		return err
	}
	fmt.Fprintf(r.stdout, "Target SSID: %s\n", displayTargetSSID(options.TargetSSID))
	fmt.Fprintf(r.stdout, "Detected interface: %s\n", plan.Interface)
	fmt.Fprintf(r.stdout, "Current SSID: %s\n", plan.CurrentSSIDUI)
	fmt.Fprintf(r.stdout, "Config path: %s\n", options.ConfigPath)
	fmt.Fprintln(r.stdout)

	if !plan.SSIDMatches && !options.NoProbe {
		fmt.Fprintln(r.stdout, "Current Wi-Fi is not the target SSID.")
		fmt.Fprintf(r.stdout, "Target SSID: %s\n", displayTargetSSID(options.TargetSSID))
		fmt.Fprintf(r.stdout, "Current SSID: %s\n", plan.CurrentSSIDUI)
		fmt.Fprintln(r.stdout)
		fmt.Fprintln(r.stdout, "JLUDrip will not send authentication packets on non-target Wi-Fi.")
		return errors.New("please connect to the target SSID and rerun setup, or use --no-probe to write config only")
	}

	exists, err := fileExists(options.ConfigPath)
	if err != nil {
		return err
	}
	if exists && !options.Force {
		overwrite, err := r.askYesNo(fmt.Sprintf("%s already exists. Overwrite? [y/N]: ", options.ConfigPath), false)
		if err != nil {
			return err
		}
		if !overwrite {
			return errors.New("setup canceled without overwriting existing config")
		}
	}

	username, err := r.askLine("JLU username: ")
	if err != nil {
		return err
	}
	if strings.TrimSpace(username) == "" {
		return errors.New("JLU username must not be empty")
	}
	password, err := r.askPassword("JLU password: ")
	if err != nil {
		return err
	}
	if password == "" {
		return errors.New("JLU password must not be empty")
	}
	fmt.Fprintln(r.stdout)

	cfg, err := setupConfig(username, password, plan.Interface, options.TargetSSID)
	if err != nil {
		return err
	}
	if err := writeSetupConfig(options.ConfigPath, cfg); err != nil {
		return err
	}
	if err := r.setConfigOwner(options.ConfigPath); err != nil {
		return err
	}
	fmt.Fprintln(r.stdout, "Writing config ... ok")

	if err := r.validator.CheckConfig(options.ConfigPath); err != nil {
		return err
	}
	fmt.Fprintln(r.stdout, "Checking config ... ok")
	if err := r.validator.InspectNet(options.ConfigPath); err != nil {
		return err
	}
	fmt.Fprintln(r.stdout, "Inspecting network ... ok")

	if !options.NoProbe && plan.SSIDMatches {
		runProbe, err := r.askYesNo("Run controlled probe and run once now? [y/N]: ", false)
		if err != nil {
			return err
		}
		if runProbe {
			if err := r.validator.ProbeFull(ctx, options.ConfigPath); err != nil {
				if isAuthenticationRejected(err) {
					fmt.Fprintln(r.stdout, "Authentication failed. Please check your JLU username and password.")
					fmt.Fprintln(r.stdout, "Config was written, but validation failed. You can rerun setup to update credentials.")
					return errors.New("authentication failed during controlled validation")
				}
				return err
			}
			fmt.Fprintln(r.stdout, "Running controlled probe ... ok")
			if err := r.validator.RunOnce(ctx, options.ConfigPath); err != nil {
				if isAuthenticationRejected(err) {
					fmt.Fprintln(r.stdout, "Authentication failed. Please check your JLU username and password.")
					fmt.Fprintln(r.stdout, "Config was written, but validation failed. You can rerun setup to update credentials.")
					return errors.New("authentication failed during run once")
				}
				return err
			}
			fmt.Fprintln(r.stdout, "Running once ... ok")
		}
	}

	fmt.Fprintln(r.stdout)
	fmt.Fprintln(r.stdout, "Setup completed.")
	if options.NoService {
		return nil
	}
	enable := options.EnableService
	if !enable {
		enable, err = r.askYesNo("Enable service at boot? [y/N]: ", false)
		if err != nil {
			return err
		}
	}
	if enable {
		if err := r.enableService(options.ConfigPath); err != nil {
			return err
		}
		fmt.Fprintln(r.stdout, "Systemd service enabled ... ok")
	}
	return nil
}

func (r setupRunner) detect(ctx context.Context, options setupOptions) (setupPlan, error) {
	if r.detector == nil {
		return setupPlan{}, errors.New("NetworkManager SSID detection is unavailable")
	}
	if options.Interface != "" {
		return r.planForInterface(ctx, options.Interface, options.TargetSSID)
	}
	ifaces, err := r.detector.WiFiInterfaces(ctx)
	if err != nil {
		return setupPlan{}, errors.New("NetworkManager is unavailable; use --interface after connecting to JLU.PC")
	}
	if len(ifaces) == 0 {
		return setupPlan{}, errors.New("no Wi-Fi interface detected; use --interface")
	}
	var candidates []setupPlan
	for _, iface := range ifaces {
		plan, err := r.planForInterface(ctx, iface, options.TargetSSID)
		if err == nil {
			candidates = append(candidates, plan)
			if plan.SSIDMatches {
				return plan, nil
			}
		}
	}
	if len(candidates) == 1 {
		return candidates[0], nil
	}
	if len(candidates) == 0 {
		return setupPlan{}, errors.New("Wi-Fi interfaces were detected, but none could be inspected")
	}
	fmt.Fprintln(r.stdout, "Multiple Wi-Fi interfaces detected:")
	for i, candidate := range candidates {
		fmt.Fprintf(r.stdout, "  %d) %s current_ssid=%s\n", i+1, candidate.Interface, candidate.CurrentSSIDUI)
	}
	index, err := r.askChoice("Select interface [1]: ", len(candidates))
	if err != nil {
		return setupPlan{}, err
	}
	return candidates[index], nil
}

func (r setupRunner) updateCredentials(ctx context.Context, options setupOptions) error {
	_ = ctx
	cfg, err := config.Load(options.ConfigPath)
	if err != nil {
		return err
	}
	fmt.Fprintf(r.stdout, "Updating credentials in: %s\n", options.ConfigPath)
	username, err := r.askLine("JLU username: ")
	if err != nil {
		return err
	}
	if strings.TrimSpace(username) == "" {
		return errors.New("JLU username must not be empty")
	}
	password, err := r.askPassword("JLU password: ")
	if err != nil {
		return err
	}
	if password == "" {
		return errors.New("JLU password must not be empty")
	}
	cfg.Username = strings.TrimSpace(username)
	cfg.Password = password
	if err := cfg.Validate(); err != nil {
		return err
	}
	if err := writeSetupConfig(options.ConfigPath, cfg); err != nil {
		return err
	}
	if err := r.setConfigOwner(options.ConfigPath); err != nil {
		return err
	}
	fmt.Fprintln(r.stdout, "Writing config ... ok")
	if err := r.validator.CheckConfig(options.ConfigPath); err != nil {
		return err
	}
	fmt.Fprintln(r.stdout, "Checking config ... ok")
	if options.NoService {
		fmt.Fprintln(r.stdout, "Credentials updated.")
		return nil
	}
	reload := options.ReloadService
	if !reload && r.system != nil && r.system.ServiceActive() {
		reload, err = r.askYesNo("Reload running JLUDrip service now? [Y/n]: ", true)
		if err != nil {
			return err
		}
	}
	if reload {
		if r.system == nil {
			return errors.New("systemd integration is unavailable")
		}
		if err := r.system.ReloadService(); err != nil {
			return err
		}
		fmt.Fprintln(r.stdout, "Service reload requested ... ok")
	}
	fmt.Fprintln(r.stdout, "Credentials updated.")
	return nil
}

func isAuthenticationRejected(err error) bool {
	var probeErr *probe.Error
	if errors.As(err, &probeErr) {
		return isCredentialClass(probeErr.Class)
	}
	var sessionErr *session.Error
	if errors.As(err, &sessionErr) {
		return isCredentialClass(sessionErr.Class)
	}
	return false
}

func isCredentialClass(class retry.Class) bool {
	return class == retry.ClassAuthReject || class == retry.ClassCredential || class == retry.ClassPolicy
}

func (r setupRunner) planForInterface(ctx context.Context, iface, targetSSID string) (setupPlan, error) {
	info, err := netinfo.Inspect(iface)
	if err != nil {
		return setupPlan{}, err
	}
	if !info.Up() {
		return setupPlan{}, fmt.Errorf("interface %s is not up", iface)
	}
	if len(info.IPv4) == 0 {
		return setupPlan{}, fmt.Errorf("interface %s has no IPv4 address", iface)
	}
	ssid, ok, err := r.detector.CurrentSSID(ctx, iface)
	if err != nil {
		return setupPlan{Interface: iface, CurrentSSIDUI: "<unknown>"}, nil
	}
	plan := setupPlan{Interface: iface, SSIDKnown: ok, CurrentSSIDUI: "<unknown>"}
	if ok && ssid == targetSSID {
		plan.SSIDMatches = true
		plan.CurrentSSIDUI = "<target>"
	} else if ok {
		plan.CurrentSSIDUI = "<not-target>"
	}
	return plan, nil
}

func (r setupRunner) askLine(prompt string) (string, error) {
	fmt.Fprint(r.stdout, prompt)
	value, err := r.in.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return strings.TrimSpace(value), nil
}

func (r setupRunner) askPassword(prompt string) (string, error) {
	fmt.Fprint(r.stdout, prompt)
	if file, ok := r.stdin.(*os.File); ok && term.IsTerminal(int(file.Fd())) {
		data, err := term.ReadPassword(int(file.Fd()))
		fmt.Fprintln(r.stdout)
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(data)), nil
	}
	value, err := r.in.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return strings.TrimSpace(value), nil
}

func (r setupRunner) askYesNo(prompt string, defaultYes bool) (bool, error) {
	value, err := r.askLine(prompt)
	if err != nil {
		return false, err
	}
	if value == "" {
		return defaultYes, nil
	}
	switch strings.ToLower(value) {
	case "y", "yes":
		return true, nil
	case "n", "no":
		return false, nil
	default:
		return false, errors.New("please answer y or n")
	}
}

func (r setupRunner) askChoice(prompt string, total int) (int, error) {
	value, err := r.askLine(prompt)
	if err != nil {
		return 0, err
	}
	if value == "" {
		return 0, nil
	}
	choice, err := strconv.Atoi(value)
	if err != nil || choice < 1 || choice > total {
		return 0, fmt.Errorf("choice must be in range 1..%d", total)
	}
	return choice - 1, nil
}

func (r setupRunner) setConfigOwner(path string) error {
	if r.system != nil && r.system.UserExists("jludrip") {
		return r.system.ChownConfig(path, "jludrip", "jludrip")
	}
	fmt.Fprintln(r.stderr, "warning: service user jludrip not found; config kept as current owner mode 0600")
	return nil
}

func (r setupRunner) enableService(path string) error {
	if r.system == nil {
		return errors.New("systemd integration is unavailable")
	}
	if !r.system.BinaryExists("/usr/local/bin/jludrip") {
		return errors.New("/usr/local/bin/jludrip not found; install the binary before enabling service")
	}
	if err := r.system.EnsureUser("jludrip"); err != nil {
		return err
	}
	if err := r.system.InstallUnit(); err != nil {
		return err
	}
	if err := r.system.ChownConfig(path, "jludrip", "jludrip"); err != nil {
		return err
	}
	if err := r.system.DaemonReload(); err != nil {
		return err
	}
	return r.system.EnableNow()
}

func setupConfig(username, password, iface, targetSSID string) (config.Config, error) {
	cfg := config.Default()
	cfg.Server = "auth.jlu.edu.cn"
	cfg.Username = strings.TrimSpace(username)
	cfg.Password = password
	cfg.Interface = iface
	cfg.TargetSSID = targetSSID
	cfg.Hostname = "popos-server"
	if hostname, err := os.Hostname(); err == nil && hostname != "" {
		cfg.Hostname = hostname
	}
	cfg.OSInfo = "Linux"
	if err := cfg.Validate(); err != nil {
		return config.Config{}, err
	}
	return cfg, nil
}

func writeSetupConfig(path string, cfg config.Config) error {
	var buffer bytes.Buffer
	encoder := toml.NewEncoder(&buffer)
	if err := encoder.Encode(cfg); err != nil {
		return fmt.Errorf("encode generated config: %w", err)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".config.toml.tmp-*")
	if err != nil {
		return err
	}
	tmp := file.Name()
	defer os.Remove(tmp)
	if err := file.Chmod(0o600); err != nil {
		_ = file.Close()
		return err
	}
	if _, err := file.Write(buffer.Bytes()); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

func validateSetupTargetSSID(value string) error {
	cfg := config.Default()
	cfg.Server = "auth.jlu.edu.cn"
	cfg.Username = "synthetic_user"
	cfg.Password = "synthetic-secret"
	cfg.Interface = "synthetic0"
	cfg.TargetSSID = value
	return cfg.Validate()
}

func fileExists(path string) (bool, error) {
	_, err := os.Stat(path)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return false, err
}

type realSetupValidator struct{}

func (realSetupValidator) CheckConfig(path string) error {
	_, err := config.Load(path)
	return err
}

func (realSetupValidator) InspectNet(path string) error {
	cfg, err := config.Load(path)
	if err != nil {
		return err
	}
	info, err := netinfo.Inspect(cfg.Interface)
	if err != nil {
		return err
	}
	if _, err := netinfo.ResolveBindIPv4(info, cfg.BindIP); err != nil {
		return err
	}
	_, err = netinfo.ResolveMAC(info, cfg.MAC)
	return err
}

func (realSetupValidator) ProbeFull(ctx context.Context, path string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	return runProbeWithContext(ctx, []string{
		"--config", path,
		"--confirm-real-network",
		"--stage", "full",
		"--heartbeat-rounds", "3",
		"--max-requests", "14",
	}, io.Discard, io.Discard)
}

func (realSetupValidator) RunOnce(ctx context.Context, path string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	return runClient(ctx, []string{"--config", path, "--once"}, io.Discard, io.Discard)
}

type realSetupSystem struct{}

func (realSetupSystem) UserExists(name string) bool {
	_, err := user.Lookup(name)
	return err == nil
}

func (realSetupSystem) EnsureUser(name string) error {
	if (realSetupSystem{}).UserExists(name) {
		return nil
	}
	return fixedCommand("useradd", "--system", "--user-group", "--no-create-home", "--home-dir", "/nonexistent", "--shell", "/usr/sbin/nologin", name)
}

func (realSetupSystem) InstallUnit() error {
	if err := os.MkdirAll("/etc/systemd/system", 0o755); err != nil {
		return err
	}
	return os.WriteFile("/etc/systemd/system/jludrip.service", []byte(systemdUnitTemplate), 0o644)
}

func (realSetupSystem) ChownConfig(path, userName, groupName string) error {
	u, err := user.Lookup(userName)
	if err != nil {
		return err
	}
	g, err := user.LookupGroup(groupName)
	if err != nil {
		return err
	}
	uid, err := strconv.Atoi(u.Uid)
	if err != nil {
		return err
	}
	gid, err := strconv.Atoi(g.Gid)
	if err != nil {
		return err
	}
	if err := os.Chown(path, uid, gid); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

func (realSetupSystem) DaemonReload() error {
	return fixedCommand("systemctl", "daemon-reload")
}

func (realSetupSystem) EnableNow() error {
	return fixedCommand("systemctl", "enable", "--now", "jludrip.service")
}

func (realSetupSystem) ServiceActive() bool {
	return fixedCommand("systemctl", "is-active", "--quiet", "jludrip.service") == nil
}

func (realSetupSystem) ReloadService() error {
	return fixedCommand("systemctl", "reload", "jludrip.service")
}

func (realSetupSystem) BinaryExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func fixedCommand(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	return cmd.Run()
}

const systemdUnitTemplate = `[Unit]
Description=JLU.PC DrCOM UDP authentication client
Wants=network-online.target
After=NetworkManager.service network-online.target

[Service]
Type=simple
User=jludrip
Group=jludrip
ExecStart=/usr/local/bin/jludrip run --config /etc/jludrip/config.toml
ExecReload=/bin/kill -HUP $MAINPID
Restart=always
RestartSec=5s
TimeoutStopSec=8s
KillSignal=SIGTERM
NoNewPrivileges=yes
PrivateTmp=yes
ProtectSystem=strict
ProtectHome=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
RestrictAddressFamilies=AF_INET AF_UNIX AF_NETLINK
RestrictSUIDSGID=yes
LockPersonality=yes
MemoryDenyWriteExecute=yes
LimitCORE=0
UMask=0077

[Install]
WantedBy=multi-user.target
`

var _ setupDetector = networkmanager.Checker{}
