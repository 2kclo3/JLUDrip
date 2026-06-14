# JLUDrip

JLUDrip is a minimal Go implementation of the JLU.PC / DrCOM D UDP authentication protocol for a user's own authorized account. It does not implement 802.1x, PPPoE, raw sockets, account sharing, device-limit bypasses, a GUI, or a web service.

The current build is **not ready for long-running deployment**. Protocol profile constants remain unverified against the current JLU.PC environment.

## Commands

```text
jludrip --version
jludrip check-config --config <path>
jludrip inspect-net --config <path>
jludrip probe --config <path> --confirm-real-network [options]
```

`probe` is a bounded, one-shot field-validation tool. For a non-localhost server it refuses to run unless `--confirm-real-network` is present. It only contacts the configured `server:port`, uses one configured profile, never scans or rotates MAC/IP values, and never starts a long-running heartbeat loop.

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

Keep passwords only in a configuration file with mode `0600`. Do not place them in command arguments, logs, environment variables, or systemd units. See [`configs/config.example.toml`](configs/config.example.toml).

## Configuration Fields

The strict TOML decoder accepts exactly these keys:

- Top level: `server`, `port`, `username`, `password`, `interface`, `bind_ip`, `mac`, `hostname`, `os_info`, `heartbeat_interval`.
- `[reconnect]`: `initial_delay`, `max_delay`, `multiplier`, `jitter`.
- `[profile]`: `name`, `challenge_version`, `auth_version`, `adapter_num`, `control_check`, `ip_dog`, `initial_keepalive_version`, `bind_local_port`, `local_port`.

TOML basic strings (`"value"`) and literal strings (`'value'`) are both supported. Unknown keys are rejected with their full dotted name and source position. Decoder errors include the file, line, and column but never echo source lines, usernames, or passwords.

## Development

All automated network tests use an artificial UDP server bound to `127.0.0.1` and synthetic data.

```bash
go fmt ./...
go test ./...
go vet ./...
go test -race ./...
make build-linux-amd64
```
