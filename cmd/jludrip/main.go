package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/2kclo3/JLUDrip/internal/config"
	securelog "github.com/2kclo3/JLUDrip/internal/logging"
	"github.com/2kclo3/JLUDrip/internal/netinfo"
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
	case "run":
		return errors.New("run is not implemented in this stage")
	default:
		printUsage(stderr)
		return fmt.Errorf("unknown command %q", args[0])
	}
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
}
