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
	ssidChecker        netstate.SSIDChecker = networkmanager.New()
	runSSIDPollDelay                        = 3 * time.Second
	runSSIDLogInterval                      = time.Minute
)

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

func runClient(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	set := flag.NewFlagSet("run", flag.ContinueOnError)
	set.SetOutput(stderr)
	path := set.String("config", "", "path to TOML configuration file")
	once := set.Bool("once", false, "exit after one successful heartbeat round and best-effort logout")
	maxRuntime := set.Duration("max-runtime", 0, "optional total runtime limit")
	jsonLog := set.Bool("json-log", false, "write structured JSON logs")
	logHeartbeats := set.Bool("log-heartbeats", false, "write redacted heartbeat summary logs")
	if err := set.Parse(args); err != nil {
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
	cfg, err := config.Load(*path)
	if err != nil {
		return err
	}
	profile, err := probe.ProfileFromConfig(cfg.Profile)
	if err != nil {
		return errors.New("validated current-environment profile is invalid")
	}
	backoff, err := retry.NewBackoff(
		cfg.Reconnect.InitialDelay.Duration(),
		cfg.Reconnect.MaxDelay.Duration(),
		cfg.Reconnect.Multiplier,
		cfg.Reconnect.Jitter,
		nil,
	)
	if err != nil {
		return errors.New("reconnect configuration is invalid")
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

	lastSSIDLog := time.Time{}
	pendingReauthReason := ""
	for {
		client, err := buildSessionClient(ctx, cfg, profile, backoff, logger, *once, *logHeartbeats)
		if err == nil {
			if pendingReauthReason != "" {
				logger.Info("reauthenticating", "reason", pendingReauthReason)
				pendingReauthReason = ""
			}
			sessionCtx, cancelSession := context.WithCancel(ctx)
			var ssidLost atomic.Bool
			stopMonitor := startTargetSSIDMonitor(sessionCtx, cfg.Interface, cfg.TargetSSID, logger, cancelSession, &ssidLost)
			runErr := client.Run(sessionCtx)
			cancelSession()
			stopMonitor()
			if ssidLost.Load() {
				pendingReauthReason = "target_ssid_restored"
				if !waitForRunRetry(ctx, runSSIDPollDelay) {
					return nil
				}
				continue
			}
			if runErr == nil || *once {
				return runErr
			}
			var sessionErr *session.Error
			if !errors.As(runErr, &sessionErr) || (sessionErr.Class != retry.ClassCredential && sessionErr.Class != retry.ClassPolicy) {
				return runErr
			}
			delay := cfg.Reconnect.MaxDelay.Duration()
			logger.Info("authentication rejected; low-frequency retry scheduled", "class", sessionErr.Class, "delay", delay)
			if !waitForRunRetry(ctx, delay) {
				return nil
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
			if !waitForRunRetry(ctx, runSSIDPollDelay) {
				return nil
			}
			pendingReauthReason = "target_ssid_restored"
			continue
		}
		delay := backoff.Next()
		logger.Info("waiting for configured network", "class", retry.ClassTransient, "delay", delay, "interface", cfg.Interface)
		if !waitForRunRetry(ctx, delay) {
			return nil
		}
		pendingReauthReason = "network_restored"
	}
}

func waitForRunRetry(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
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

func buildSessionClient(ctx context.Context, cfg config.Config, profile drcomd.Profile, backoff *retry.Backoff, logger session.Logger, once bool, logHeartbeats bool) (*session.Client, error) {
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
	fmt.Fprintln(w, "  jludrip setup [--config <path>] [--no-probe] [--no-service] [--enable-service] [--interface <name>]")
	fmt.Fprintln(w, "  jludrip probe --config <path> --confirm-real-network [--stage challenge|login|heartbeat|logout|full] [--skip-ssid-check]")
	fmt.Fprintln(w, "  jludrip run --config <path> [--once] [--max-runtime <duration>] [--json-log] [--log-heartbeats]")
}
