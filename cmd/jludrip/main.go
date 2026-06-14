package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/2kclo3/JLUDrip/internal/config"
	securelog "github.com/2kclo3/JLUDrip/internal/logging"
	"github.com/2kclo3/JLUDrip/internal/netinfo"
	"github.com/2kclo3/JLUDrip/internal/netstate"
	"github.com/2kclo3/JLUDrip/internal/netstate/networkmanager"
	"github.com/2kclo3/JLUDrip/internal/probe"
	"github.com/2kclo3/JLUDrip/internal/protocol/drcomd"
	"github.com/2kclo3/JLUDrip/internal/retry"
	"github.com/2kclo3/JLUDrip/internal/session"
	"github.com/2kclo3/JLUDrip/internal/transport"
	"github.com/2kclo3/JLUDrip/internal/version"
)

var (
	ssidChecker            netstate.SSIDChecker = networkmanager.New()
	runSSIDPollDelay                            = 5 * time.Second
	runSSIDLogInterval                          = time.Minute
	runConfigCheckInterval                      = time.Minute
	runReloadSignal                             = realRunReloadSignal
)

type reloadSignalFunc func(context.Context) (<-chan struct{}, func())

func realRunReloadSignal(ctx context.Context) (<-chan struct{}, func()) {
	signals := make(chan os.Signal, 1)
	reloads := make(chan struct{}, 1)
	done := make(chan struct{})
	signal.Notify(signals, syscall.SIGHUP)
	go func() {
		defer close(reloads)
		for {
			select {
			case <-ctx.Done():
				return
			case <-done:
				return
			case <-signals:
				select {
				case reloads <- struct{}{}:
				default:
				}
			}
		}
	}()
	stop := func() {
		signal.Stop(signals)
		close(done)
	}
	return reloads, stop
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := runWithContext(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	return runWithContext(context.Background(), args, stdout, stderr)
}

func runWithContext(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 1 && (args[0] == "--version" || args[0] == "version") {
		fmt.Fprintln(stdout, version.String())
		return nil
	}
	if len(args) == 0 {
		printUsage(stderr)
		return errors.New("a command is required")
	}

	switch args[0] {
	case "check-config":
		return checkConfig(args[1:], stdout, stderr)
	case "inspect-net":
		return inspectNet(args[1:], stdout, stderr)
	case "probe":
		return runProbe(args[1:], stdout, stderr)
	case "run":
		return runClient(ctx, args[1:], stdout, stderr)
	case "setup":
		return runSetup(ctx, args[1:], os.Stdin, stdout, stderr)
	default:
		printUsage(stderr)
		return fmt.Errorf("unknown command %q", args[0])
	}
}

type runLoadedConfig struct {
	cfg         config.Config
	profile     drcomd.Profile
	backoff     *retry.Backoff
	fingerprint configFingerprint
}

type configFingerprint struct {
	modTime time.Time
	size    int64
}

func loadRunConfig(path string) (runLoadedConfig, error) {
	cfg, err := config.Load(path)
	if err != nil {
		return runLoadedConfig{}, err
	}
	profile, err := probe.ProfileFromConfig(cfg.Profile)
	if err != nil {
		return runLoadedConfig{}, errors.New("validated current-environment profile is invalid")
	}
	backoff, err := retry.NewBackoff(
		cfg.Reconnect.InitialDelay.Duration(),
		cfg.Reconnect.MaxDelay.Duration(),
		cfg.Reconnect.Multiplier,
		cfg.Reconnect.Jitter,
		nil,
	)
	if err != nil {
		return runLoadedConfig{}, errors.New("reconnect configuration is invalid")
	}
	fingerprint, err := readConfigFingerprint(path)
	if err != nil {
		return runLoadedConfig{}, err
	}
	return runLoadedConfig{cfg: cfg, profile: profile, backoff: backoff, fingerprint: fingerprint}, nil
}

func readConfigFingerprint(path string) (configFingerprint, error) {
	info, err := os.Stat(path)
	if err != nil {
		return configFingerprint{}, err
	}
	return configFingerprint{modTime: info.ModTime(), size: info.Size()}, nil
}

func configChanged(path string, previous configFingerprint) bool {
	current, err := readConfigFingerprint(path)
	if err != nil {
		return true
	}
	return !current.modTime.Equal(previous.modTime) || current.size != previous.size
}

func runClient(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	set := flag.NewFlagSet("run", flag.ContinueOnError)
	set.SetOutput(stderr)
	path := set.String("config", "", "path to TOML configuration file")
	once := set.Bool("once", false, "exit after one successful heartbeat round and best-effort logout")
	maxRuntime := set.Duration("max-runtime", 0, "optional total runtime limit")
	jsonLog := set.Bool("json-log", false, "write structured JSON logs")
	logHeartbeats := set.Bool("log-heartbeats", false, "write redacted heartbeat summary logs")
	heartbeatLogEvery := set.Int("heartbeat-log-every", 100, "successful heartbeat summary interval when --log-heartbeats is set")
	if err := set.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if set.NArg() != 0 {
		return errors.New("unexpected positional arguments")
	}
	if *path == "" {
		return errors.New("--config is required")
	}
	if *maxRuntime < 0 {
		return errors.New("--max-runtime must not be negative")
	}
	if *heartbeatLogEvery <= 0 {
		return errors.New("--heartbeat-log-every must be at least 1")
	}
	loaded, err := loadRunConfig(*path)
	if err != nil {
		return err
	}
	logger := securelog.New(stdout, slog.LevelInfo)
	if *jsonLog {
		logger = securelog.NewJSON(stdout, slog.LevelInfo)
	}
	if *maxRuntime > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, *maxRuntime)
		defer cancel()
	}
	reloadCh, stopReload := runReloadSignal(ctx)
	defer stopReload()

	lastSSIDLog := time.Time{}
	lastCredentialLog := time.Time{}
	pendingReauthReason := ""
	for {
		cfg := loaded.cfg
		client, err := buildSessionClient(ctx, cfg, loaded.profile, loaded.backoff, logger, *once, *logHeartbeats, *heartbeatLogEvery)
		if err == nil {
			if pendingReauthReason != "" {
				logger.Info("reauthenticating", "reason", pendingReauthReason)
				pendingReauthReason = ""
			}
			sessionCtx, cancelSession := context.WithCancel(ctx)
			var ssidLost atomic.Bool
			stopMonitor := startTargetSSIDMonitor(sessionCtx, cfg.Interface, cfg.TargetSSID, logger, cancelSession, &ssidLost)
			runDone := make(chan error, 1)
			go func() { runDone <- client.Run(sessionCtx) }()
			runErr, reload, contextDone := waitForSessionOrReload(ctx, *path, loaded.fingerprint, reloadCh, runDone, logger, cancelSession)
			cancelSession()
			stopMonitor()
			if contextDone {
				return nil
			}
			if reload != nil {
				loaded = *reload
				pendingReauthReason = "config_reloaded"
				continue
			}
			if ssidLost.Load() {
				pendingReauthReason = "target_ssid_restored"
				if event := waitForRunRetry(ctx, *path, loaded.fingerprint, reloadCh, runSSIDPollDelay, logger); event.contextDone {
					return nil
				} else if event.reload != nil {
					loaded = *event.reload
					pendingReauthReason = "config_reloaded"
				}
				continue
			}
			if runErr == nil || *once {
				return runErr
			}
			var sessionErr *session.Error
			if !errors.As(runErr, &sessionErr) || (sessionErr.Class != retry.ClassAuthReject && sessionErr.Class != retry.ClassCredential && sessionErr.Class != retry.ClassPolicy) {
				return runErr
			}
			if lastCredentialLog.IsZero() || time.Since(lastCredentialLog) >= runSSIDLogInterval {
				logger.Info("waiting for valid credentials; rerun setup or update config",
					"state", session.StateWaitingForValidCredentials,
					"error_class", sessionErr.Class,
					"next_action", "wait_for_valid_credentials",
				)
				lastCredentialLog = time.Now()
			}
			event := waitForCredentialReload(ctx, *path, loaded.fingerprint, reloadCh, logger)
			if event.contextDone {
				return nil
			}
			if event.reload != nil {
				loaded = *event.reload
				pendingReauthReason = "config_reloaded"
			}
			continue
		}
		var sessionConfigError *session.ConfigError
		if errors.As(err, &sessionConfigError) {
			return err
		}
		if errors.Is(err, errLocalPortUnavailable) {
			return err
		}
		if errors.Is(err, errTargetSSIDMismatch) || errors.Is(err, errTargetSSIDUnknown) {
			reason := "ssid_mismatch"
			if errors.Is(err, errTargetSSIDUnknown) {
				reason = "ssid_unknown"
			}
			if lastSSIDLog.IsZero() || time.Since(lastSSIDLog) >= runSSIDLogInterval {
				logger.Info("waiting for target SSID",
					"state", session.StateWaitingForTargetSSID,
					"reason", reason,
					"target_ssid", displayTargetSSID(cfg.TargetSSID),
					"interface", cfg.Interface,
				)
				lastSSIDLog = time.Now()
			}
			event := waitForRunRetry(ctx, *path, loaded.fingerprint, reloadCh, runSSIDPollDelay, logger)
			if event.contextDone {
				return nil
			}
			if event.reload != nil {
				loaded = *event.reload
				pendingReauthReason = "config_reloaded"
				continue
			}
			pendingReauthReason = "target_ssid_restored"
			continue
		}
		delay := loaded.backoff.Next()
		logger.Info("waiting for configured network", "class", retry.ClassTransient, "delay", delay, "interface", cfg.Interface)
		event := waitForRunRetry(ctx, *path, loaded.fingerprint, reloadCh, delay, logger)
		if event.contextDone {
			return nil
		}
		if event.reload != nil {
			loaded = *event.reload
			pendingReauthReason = "config_reloaded"
			continue
		}
		pendingReauthReason = "network_restored"
	}
}

type runWaitEvent struct {
	reload      *runLoadedConfig
	contextDone bool
}

func waitForRunRetry(ctx context.Context, path string, fingerprint configFingerprint, reloadCh <-chan struct{}, delay time.Duration, logger session.Logger) runWaitEvent {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	ticker := time.NewTicker(runConfigCheckInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return runWaitEvent{contextDone: true}
		case <-reloadCh:
			return runWaitEvent{reload: tryLoadRunConfig(path, logger)}
		case <-ticker.C:
			if configChanged(path, fingerprint) {
				return runWaitEvent{reload: tryLoadRunConfig(path, logger)}
			}
		case <-timer.C:
			return runWaitEvent{}
		}
	}
}

func waitForCredentialReload(ctx context.Context, path string, fingerprint configFingerprint, reloadCh <-chan struct{}, logger session.Logger) runWaitEvent {
	ticker := time.NewTicker(runConfigCheckInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return runWaitEvent{contextDone: true}
		case <-reloadCh:
			return runWaitEvent{reload: tryLoadRunConfig(path, logger)}
		case <-ticker.C:
			if configChanged(path, fingerprint) {
				return runWaitEvent{reload: tryLoadRunConfig(path, logger)}
			}
		}
	}
}

func waitForSessionOrReload(ctx context.Context, path string, fingerprint configFingerprint, reloadCh <-chan struct{}, runDone <-chan error, logger session.Logger, cancelSession context.CancelFunc) (error, *runLoadedConfig, bool) {
	ticker := time.NewTicker(runConfigCheckInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			cancelSession()
			<-runDone
			return nil, nil, true
		case err := <-runDone:
			return err, nil, false
		case <-reloadCh:
			if loaded := tryLoadRunConfig(path, logger); loaded != nil {
				cancelSession()
				<-runDone
				return nil, loaded, false
			}
		case <-ticker.C:
			if configChanged(path, fingerprint) {
				if loaded := tryLoadRunConfig(path, logger); loaded != nil {
					cancelSession()
					<-runDone
					return nil, loaded, false
				}
			}
		}
	}
}

func tryLoadRunConfig(path string, logger session.Logger) *runLoadedConfig {
	logger.Info("config changed; reloading", "state", session.StateReloadingConfig)
	loaded, err := loadRunConfig(path)
	if err != nil {
		logger.Info("config reload failed", "error_class", "config_reload_failed")
		return nil
	}
	logger.Info("config reloaded", "error_class", "config_reloaded")
	return &loaded
}

func ensureTargetSSID(ctx context.Context, info netinfo.Info, targetSSID string) error {
	state, err := netstate.Evaluate(ctx, ssidChecker, info, targetSSID)
	if err != nil {
		return errTargetSSIDUnknown
	}
	if !state.Up || !state.HasIPv4 {
		return errors.New("configured interface is unavailable")
	}
	if !state.SSIDKnown {
		return errTargetSSIDUnknown
	}
	if !state.SSIDMatchesTarget {
		return errTargetSSIDMismatch
	}
	return nil
}

func startTargetSSIDMonitor(ctx context.Context, iface, targetSSID string, logger session.Logger, cancel context.CancelFunc, lost *atomic.Bool) func() {
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(runSSIDPollDelay)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if targetSSIDStillActive(ctx, iface, targetSSID) {
					continue
				}
				lost.Store(true)
				logger.Info("target SSID no longer active; stopping session",
					"state", session.StateWaitingForTargetSSID,
					"target_ssid", displayTargetSSID(targetSSID),
					"interface", iface,
				)
				cancel()
				return
			}
		}
	}()
	return func() {
		select {
		case <-done:
		case <-time.After(runSSIDPollDelay + time.Second):
		}
	}
}

func targetSSIDStillActive(ctx context.Context, iface, targetSSID string) bool {
	if ssidChecker == nil {
		return false
	}
	ssid, ok, err := ssidChecker.CurrentSSID(ctx, iface)
	return err == nil && ok && ssid == targetSSID
}

var (
	errLocalPortUnavailable = errors.New("configured local UDP port could not be bound; check whether it is occupied")
	errTargetSSIDMismatch   = errors.New("current Wi-Fi SSID does not match target_ssid")
	errTargetSSIDUnknown    = errors.New("current Wi-Fi SSID could not be confirmed")
)

func buildSessionClient(ctx context.Context, cfg config.Config, profile drcomd.Profile, backoff *retry.Backoff, logger session.Logger, once bool, logHeartbeats bool, heartbeatLogEvery int) (*session.Client, error) {
	info, err := netinfo.Inspect(cfg.Interface)
	if err != nil || !info.Up() {
		return nil, errors.New("configured interface is unavailable")
	}
	bindIP, err := netinfo.ResolveBindIPv4(info, cfg.BindIP)
	if err != nil {
		if !strings.EqualFold(cfg.BindIP, "auto") {
			return nil, &session.ConfigError{Field: "configured bind_ip does not belong to the interface"}
		}
		return nil, err
	}
	if err := ensureTargetSSID(ctx, info, cfg.TargetSSID); err != nil {
		return nil, err
	}
	mac, err := netinfo.ResolveMAC(info, cfg.MAC)
	if err != nil {
		if !strings.EqualFold(cfg.MAC, "auto") {
			return nil, &session.ConfigError{Field: "configured MAC is not usable"}
		}
		return nil, &session.ConfigError{Field: "interface has no usable MAC; configure mac explicitly"}
	}
	resolvedIP, err := resolveConfiguredIPv4(ctx, cfg.Server)
	if err != nil {
		return nil, err
	}
	localPort := 0
	if cfg.Profile.BindLocalPort {
		localPort = cfg.Profile.LocalPort
	}
	udpTransport, err := transport.NewUDP(
		&net.UDPAddr{IP: bindIP, Port: localPort},
		&net.UDPAddr{IP: resolvedIP, Port: cfg.Port},
		3*time.Second,
	)
	if err != nil {
		if cfg.Profile.BindLocalPort {
			return nil, errLocalPortUnavailable
		}
		return nil, errors.New("local UDP transport could not be created")
	}
	maxHeartbeatRounds := 0
	if once {
		maxHeartbeatRounds = 1
	}
	logger.Info("configured network selected",
		"server_resolved_redacted", securelog.RedactIP(resolvedIP.String()),
		"port", cfg.Port,
		"interface", cfg.Interface,
		"bind_ip_redacted", securelog.RedactIP(bindIP.String()),
		"mac_redacted", securelog.RedactMAC(mac.String()),
		"profile_status", probe.ProfileStatus(profile),
	)
	client, err := session.New(udpTransport, session.Config{
		Profile:                   profile,
		Credentials:               session.Credentials{Username: cfg.Username, Password: cfg.Password},
		MAC:                       drcomd.MAC(mac),
		Hostname:                  cfg.Hostname,
		OSInfo:                    cfg.OSInfo,
		HeartbeatInterval:         cfg.HeartbeatInterval.Duration(),
		HeartbeatFailureThreshold: 3,
		ExchangeTimeout:           3 * time.Second,
		LogoutTimeout:             3 * time.Second,
		SendKeep40Extra:           true,
		LogHeartbeats:             logHeartbeats,
		HeartbeatLogEvery:         heartbeatLogEvery,
		MaxHeartbeatRounds:        maxHeartbeatRounds,
		Backoff:                   backoff,
		Logger:                    logger,
	})
	if err != nil {
		_ = udpTransport.Close()
		return nil, err
	}
	return client, nil
}

func runProbe(args []string, stdout, stderr io.Writer) error {
	return runProbeWithContext(context.Background(), args, stdout, stderr)
}

func runProbeWithContext(parent context.Context, args []string, stdout, stderr io.Writer) error {
	set := flag.NewFlagSet("probe", flag.ContinueOnError)
	set.SetOutput(stderr)
	path := set.String("config", "", "path to TOML configuration file")
	confirm := set.Bool("confirm-real-network", false, "confirm sending bounded UDP authentication probes")
	stageValue := set.String("stage", string(probe.StageChallenge), "challenge, login, heartbeat, logout, or full")
	maxRequests := set.Int("max-requests", probe.DefaultMaxRequests, "total request limit")
	totalTimeout := set.Duration("total-timeout", probe.DefaultTotalTimeout, "total probe timeout")
	ioTimeout := set.Duration("io-timeout", probe.DefaultIOTimeout, "per-request I/O timeout")
	noLogout := set.Bool("no-logout", false, "skip best-effort logout")
	heartbeatRounds := set.Int("heartbeat-rounds", probe.DefaultHeartbeatRounds, "heartbeat rounds, maximum 3")
	jsonOutput := set.Bool("json", false, "write a redacted JSON result")
	skipSSIDCheck := set.Bool("skip-ssid-check", false, "development only: skip target SSID gating")
	if err := set.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if set.NArg() != 0 {
		return errors.New("unexpected positional arguments")
	}
	if *path == "" {
		return errors.New("--config is required")
	}
	cfg, err := config.Load(*path)
	if err != nil {
		return err
	}
	stage, err := probe.ParseStage(*stageValue)
	if err != nil {
		return err
	}
	options := probe.Options{
		Stage:              stage,
		ConfirmRealNetwork: *confirm,
		MaxRequests:        *maxRequests,
		TotalTimeout:       *totalTimeout,
		IOTimeout:          *ioTimeout,
		NoLogout:           *noLogout,
		HeartbeatRounds:    *heartbeatRounds,
	}
	if err := probe.ValidateOptions(cfg, options); err != nil {
		return err
	}
	if probe.RequiresConfirmation(cfg.Server) && !options.ConfirmRealNetwork {
		return errors.New("--confirm-real-network is required; probe sends a small number of UDP authentication packets to the configured server")
	}

	ctx, cancel := context.WithTimeout(parent, options.TotalTimeout)
	defer cancel()
	info, err := netinfo.Inspect(cfg.Interface)
	if err != nil {
		return err
	}
	bindIP, err := netinfo.ResolveBindIPv4(info, cfg.BindIP)
	if err != nil {
		return err
	}
	mac, err := netinfo.ResolveMAC(info, cfg.MAC)
	if err != nil {
		return err
	}
	if !*skipSSIDCheck {
		if err := ensureTargetSSID(ctx, info, cfg.TargetSSID); err != nil {
			if errors.Is(err, errTargetSSIDMismatch) {
				return errors.New("current Wi-Fi SSID does not match target_ssid; refusing to send probe packets")
			}
			return errors.New("current Wi-Fi SSID could not be confirmed; refusing to send probe packets")
		}
	}
	resolvedIP, err := resolveConfiguredIPv4(ctx, cfg.Server)
	if err != nil {
		return err
	}
	if err := probe.ValidateSafety(cfg, options, resolvedIP); err != nil {
		return err
	}
	profile, err := probe.ProfileFromConfig(cfg.Profile)
	if err != nil {
		return fmt.Errorf("configured profile is invalid")
	}
	localPort := 0
	if cfg.Profile.BindLocalPort {
		localPort = cfg.Profile.LocalPort
	}
	udpTransport, err := transport.NewUDP(
		&net.UDPAddr{IP: bindIP, Port: localPort},
		&net.UDPAddr{IP: resolvedIP, Port: cfg.Port},
		options.IOTimeout,
	)
	if err != nil {
		if cfg.Profile.BindLocalPort {
			return errors.New("configured local UDP port could not be bound; check whether it is occupied")
		}
		return errors.New("local UDP transport could not be created")
	}
	result, probeErr := probe.Run(ctx, probe.Input{
		Config:     cfg,
		Profile:    profile,
		Options:    options,
		Transport:  udpTransport,
		ResolvedIP: resolvedIP,
		BindIP:     bindIP,
		MAC:        mac,
	})
	if *jsonOutput {
		err = result.WriteJSON(stdout)
	} else {
		err = result.WriteHuman(stdout)
	}
	if err != nil {
		return err
	}
	return probeErr
}

func resolveConfiguredIPv4(ctx context.Context, server string) (net.IP, error) {
	if ip := net.ParseIP(server); ip != nil {
		if ip.To4() == nil {
			return nil, errors.New("configured server must resolve to IPv4")
		}
		return append(net.IP(nil), ip.To4()...), nil
	}
	addresses, err := net.DefaultResolver.LookupIP(ctx, "ip4", server)
	if err != nil || len(addresses) == 0 {
		return nil, errors.New("configured server could not be resolved to IPv4")
	}
	return append(net.IP(nil), addresses[0].To4()...), nil
}

func checkConfig(args []string, stdout, stderr io.Writer) error {
	path, err := parseConfigPath("check-config", args, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	cfg, err := config.Load(path)
	if err != nil {
		return err
	}
	if warning := config.PermissionWarning(path); warning != "" {
		fmt.Fprintln(stderr, "warning:", warning)
	}
	profile, err := probe.ProfileFromConfig(cfg.Profile)
	if err != nil {
		return errors.New("configured profile is invalid")
	}
	fmt.Fprintf(stdout, "configuration valid; profile=%s status=%s\n", cfg.Profile.Name, probe.ProfileStatus(profile))
	return nil
}

func inspectNet(args []string, stdout, stderr io.Writer) error {
	path, err := parseConfigPath("inspect-net", args, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	cfg, err := config.Load(path)
	if err != nil {
		return err
	}
	info, err := netinfo.Inspect(cfg.Interface)
	if err != nil {
		return err
	}
	hasIPv4 := len(info.IPv4) > 0
	bindIP, err := netinfo.ResolveBindIPv4(info, cfg.BindIP)
	if err != nil {
		return err
	}
	mac, err := netinfo.ResolveMAC(info, cfg.MAC)
	if err != nil {
		return err
	}
	ssidMatch, currentSSIDRedacted := inspectSSIDState(context.Background(), info, cfg.TargetSSID)
	fmt.Fprintf(stdout, "interface=%s up=%t has_ipv4=%t target_ssid=%s ssid_match=%s current_ssid_redacted=%s bind_ip_redacted=%s mac_redacted=%s\n",
		info.Name,
		info.Up(),
		hasIPv4,
		displayTargetSSID(cfg.TargetSSID),
		ssidMatch,
		currentSSIDRedacted,
		securelog.RedactIP(bindIP.String()),
		securelog.RedactMAC(mac.String()),
	)
	return nil
}

func displayTargetSSID(value string) string {
	if value == config.DefaultTargetSSID {
		return value
	}
	return "<configured>"
}

func inspectSSIDState(ctx context.Context, info netinfo.Info, targetSSID string) (string, string) {
	state, err := netstate.Evaluate(ctx, ssidChecker, info, targetSSID)
	if err != nil || !state.SSIDKnown {
		return "unknown", "<unknown>"
	}
	if state.SSIDMatchesTarget {
		return "true", "<target>"
	}
	return "false", "<not-target>"
}

func parseConfigPath(command string, args []string, stderr io.Writer) (string, error) {
	set := flag.NewFlagSet(command, flag.ContinueOnError)
	set.SetOutput(stderr)
	path := set.String("config", "", "path to TOML configuration file")
	if err := set.Parse(args); err != nil {
		return "", err
	}
	if set.NArg() != 0 {
		return "", errors.New("unexpected positional arguments")
	}
	if *path == "" {
		return "", errors.New("--config is required")
	}
	return *path, nil
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, "usage:")
	fmt.Fprintln(w, "  jludrip --version")
	fmt.Fprintln(w, "  jludrip check-config --config <path>")
	fmt.Fprintln(w, "  jludrip inspect-net --config <path>")
	fmt.Fprintln(w, "  jludrip setup [--config <path>] [--no-probe] [--no-service] [--enable-service] [--update-credentials] [--reload-service] [--interface <name>]")
	fmt.Fprintln(w, "  jludrip probe --config <path> --confirm-real-network [--stage challenge|login|heartbeat|logout|full] [--skip-ssid-check]")
	fmt.Fprintln(w, "  jludrip run --config <path> [--once] [--max-runtime <duration>] [--json-log] [--log-heartbeats] [--heartbeat-log-every N]")
}
