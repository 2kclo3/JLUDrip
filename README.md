# JLUDrip

JLUDrip is a minimal Go implementation of the JLU.PC / DrCOM D UDP authentication protocol for a user's own authorized account. It does not implement 802.1x, PPPoE, raw sockets, account sharing, device-limit bypasses, a GUI, or a web service.

The default profile is **validated on current environment** using redacted, user-authorized Pop!_OS/JLU.PC probe results. This status is scoped to that device, account, network, and server version; it is not a permanent compatibility guarantee.

## Quick Start

1. Download `jludrip-linux-amd64`.
2. Install it:

```bash
sudo install -m 0755 jludrip-linux-amd64 /usr/local/bin/jludrip
```

3. Connect to `JLU.PC`.
4. Run setup:

```bash
sudo jludrip setup
```

5. Enter your JLU username and password when prompted.
6. If setup validation succeeds, optionally enable the systemd service.

`setup` auto-detects the Wi-Fi interface, writes `/etc/jludrip/config.toml` with mode `0600`, runs config/network checks, and can run controlled `probe full --heartbeat-rounds 3` plus `run --once` after explicit confirmation. It does not print the password or non-target Wi-Fi names.

## Commands

```text
jludrip --version
jludrip setup [--config <path>] [--no-probe] [--no-service] [--enable-service]
              [--update-credentials] [--reload-service]
jludrip check-config --config <path>
jludrip inspect-net --config <path>
jludrip probe --config <path> --confirm-real-network [options]
jludrip run --config <path> [--once] [--max-runtime <duration>] [--json-log]
            [--log-heartbeats] [--heartbeat-log-every N]
```

`setup` is the recommended path for ordinary users. Useful options:

```bash
sudo jludrip setup --no-probe
sudo jludrip setup --interface wlp0s20f3
sudo jludrip setup --target-ssid JLU.PC
sudo jludrip setup --force
sudo jludrip setup --update-credentials --reload-service
```

Existing configs are not overwritten unless the user confirms, or `--force` is supplied.

`probe` is a bounded, one-shot field-validation tool. For a non-localhost server it refuses to run unless `--confirm-real-network` is present. It also checks `target_ssid` by default and refuses to send packets unless the configured interface is currently connected to that SSID. It only contacts the configured `server:port`, uses one configured profile, never scans or rotates MAC/IP values, and never starts a long-running heartbeat loop.

Start with challenge only:

```bash
jludrip probe --config ./config.toml --confirm-real-network \
  --stage challenge --max-requests 3 --total-timeout 30s --io-timeout 3s
```

After reviewing the redacted result, login or one complete bounded flow can be selected manually:

```bash
jludrip probe --config ./config.toml --confirm-real-network --stage login --max-requests 4
jludrip probe --config ./config.toml --confirm-real-network --stage full --max-requests 8 --json
```

`full` performs at most challenge, login, one to three explicitly bounded heartbeat rounds, and best-effort logout. Hard limits are 20 total requests, 2 minutes total time, 30 seconds per I/O operation, and 3 heartbeat rounds. Output contains redacted metadata only; do not commit real probe output without manually reviewing it for sensitive data.

Probe output names the outer datagram byte as `packet_type` and the keep40 subtype as `keepalive_type`. Address values are explicitly named `server_resolved_redacted` and `bind_ip_redacted`; they are diagnostic masks, while the UDP socket uses the real interface host address internally.

## Long-running Mode

Run one heartbeat round and logout before deployment:

```bash
jludrip run --config /etc/jludrip/config.toml --once
```

Run in the foreground for systemd supervision:

```bash
jludrip run --config /etc/jludrip/config.toml
```

`run` handles SIGINT/SIGTERM, bounded logout, heartbeat failure reconstruction, and exponential reconnect backoff. It does not daemonize or write a PID file.

`run` also enforces `target_ssid = "JLU.PC"` before every authentication attempt. When the host is connected to another Wi-Fi or the current SSID cannot be confirmed, it enters `waiting_for_target_ssid`, sends no DrCOM authentication packets, and does not log the non-target SSID name. Switching back to JLU.PC causes the next polling cycle to authenticate automatically.

If the server rejects the configured username/password, `run` enters `waiting_for_valid_credentials`, logs a redacted `auth_reject`, and waits for `SIGHUP`, `systemctl reload`, or a low-frequency config-file change check before trying again. It does not keep hitting the authentication server and should not trigger a systemd restart storm.

Heartbeat summary logs are opt-in:

```bash
jludrip run --config /etc/jludrip/config.toml --log-heartbeats
jludrip run --config /etc/jludrip/config.toml --json-log --log-heartbeats
jludrip run --config /etc/jludrip/config.toml --log-heartbeats --heartbeat-log-every 1
```

`--log-heartbeats` defaults to one success summary every 100 successful heartbeat rounds, for example `heartbeat summary round=100 successful=100 failed=0 keep40_extra_count=10 last_duration_ms=8 summary_interval=100`. Use `--heartbeat-log-every 1` only for short debugging sessions if every successful round must be visible. Failure logs are always immediate, for example `heartbeat failed attempt=531 successful_round=530 error_class=timeout consecutive_failures=1 next_action=retry`. These logs do not include credentials, full network identifiers, raw packets, salt, md5a, or tail values.

JLUDrip does not write or rotate its own log files. In systemd mode it writes stdout/stderr and journald handles retention:

```bash
journalctl -u jludrip.service -f
journalctl -u jludrip.service --since "1 hour ago"
```

Avoid long-running `... | tee -a ~/jludrip.log` unless you also manage that file yourself; ordinary files do not rotate automatically.

If you change your JLU password while the service is running, update credentials safely with:

```bash
sudo jludrip setup --update-credentials --reload-service
```

Advanced users who edit `/etc/jludrip/config.toml` manually can run `sudo systemctl reload jludrip.service` to send SIGHUP. Reload never puts the password in command arguments, environment variables, or the systemd unit.

Keep passwords only in a configuration file with mode `0600`. Do not place them in command arguments, logs, environment variables, or systemd units. See [`configs/config.example.toml`](configs/config.example.toml).

## Advanced Configuration

The strict TOML decoder accepts exactly these keys:

- Top level: `server`, `port`, `username`, `password`, `interface`, `target_ssid`, `bind_ip`, `mac`, `hostname`, `os_info`, `heartbeat_interval`.
- `[reconnect]`: `initial_delay`, `max_delay`, `multiplier`, `jitter`.
- `[profile]`: `name`, `challenge_version`, `auth_version`, `adapter_num`, `control_check`, `ip_dog`, `initial_keepalive_version`, `bind_local_port`, `local_port`.

`target_ssid` defaults to `JLU.PC`, must be 1..32 bytes, and cannot contain control characters. TOML basic strings (`"value"`) and literal strings (`'value'`) are both supported. Unknown keys are rejected with their full dotted name and source position. Decoder errors include the file, line, and column but never echo source lines, usernames, or passwords.

## Pop!_OS Installation

The shortest path is:

```bash
sudo install -m 0755 jludrip-linux-amd64 /usr/local/bin/jludrip
sudo jludrip setup
```

The repository installer can also install the binary and unit:

```bash
sudo ./scripts/install-popos.sh --binary ./dist/jludrip-linux-amd64
sudo jludrip setup
```

Or run setup from the installer:

```bash
sudo ./scripts/install-popos.sh --binary ./dist/jludrip-linux-amd64 --interactive
```

Optional recovery hooks are installed only when explicitly requested:

```bash
sudo ./scripts/install-popos.sh --binary ./dist/jludrip-linux-amd64 \
  --with-hooks --interface YOUR_WIFI_INTERFACE
```

The installer never creates credentials, overwrites an existing configuration, runs probe, or starts authentication unless `--start` is explicitly supplied. See [`docs/popos-deployment.md`](docs/popos-deployment.md).

The systemd service can remain enabled on a laptop that sometimes joins other Wi-Fi networks: JLUDrip waits silently outside the target SSID and resumes when JLU.PC is active. Do not use `probe --skip-ssid-check` on real networks except for a deliberately controlled diagnostic.

The hardened systemd unit restricts address families to `AF_INET AF_UNIX AF_NETLINK`: IPv4 UDP for DrCOM, Unix sockets for system D-Bus/NetworkManager, and netlink for Linux network interface/address state. It intentionally does not allow `AF_PACKET`.

## Development

All automated network tests use an artificial UDP server bound to `127.0.0.1` and synthetic data.

```bash
go fmt ./...
go test ./...
go vet ./...
go test -race ./...
make build-linux-amd64
```
