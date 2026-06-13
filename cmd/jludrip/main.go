package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"

	"github.com/2kclo3/JLUDrip/internal/config"
	securelog "github.com/2kclo3/JLUDrip/internal/logging"
	"github.com/2kclo3/JLUDrip/internal/netinfo"
	"github.com/2kclo3/JLUDrip/internal/probe"
	"github.com/2kclo3/JLUDrip/internal/transport"
	"github.com/2kclo3/JLUDrip/internal/version"
)

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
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
		return errors.New("run is not implemented in this stage")
	default:
		printUsage(stderr)
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func runProbe(args []string, stdout, stderr io.Writer) error {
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

	ctx, cancel := context.WithTimeout(context.Background(), options.TotalTimeout)
	defer cancel()
	resolvedIP, err := resolveConfiguredIPv4(ctx, cfg.Server)
	if err != nil {
		return err
	}
	if err := probe.ValidateSafety(cfg, options, resolvedIP); err != nil {
		return err
	}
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
	profile, err := probe.ProfileFromConfig(cfg.Profile)
	if err != nil {
		return fmt.Errorf("unverified profile is invalid")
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
	fmt.Fprintf(stdout, "configuration valid; profile=%s (unverified)\n", cfg.Profile.Name)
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
	bindIP, err := netinfo.ResolveBindIPv4(info, cfg.BindIP)
	if err != nil {
		return err
	}
	mac, err := netinfo.ResolveMAC(info, cfg.MAC)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "interface=%s up=%t bind_ip=%s mac=%s\n",
		info.Name,
		info.Up(),
		securelog.RedactIP(bindIP.String()),
		securelog.RedactMAC(mac.String()),
	)
	return nil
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
	fmt.Fprintln(w, "  jludrip probe --config <path> --confirm-real-network [--stage challenge|login|heartbeat|logout|full]")
}
