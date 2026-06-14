#!/bin/sh

set -eu

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
repo_dir=$(CDPATH= cd -- "$script_dir/.." && pwd)
binary="$repo_dir/dist/jludrip-linux-amd64"
with_hooks=false
start_service=false
interactive_setup=false
target_interface=

usage() {
    echo "usage: $0 [--binary PATH] [--with-hooks --interface NAME] [--interactive] [--start]" >&2
}

while [ "$#" -gt 0 ]; do
    case "$1" in
        --binary)
            [ "$#" -ge 2 ] || { usage; exit 2; }
            binary=$2
            shift 2
            ;;
        --with-hooks)
            with_hooks=true
            shift
            ;;
        --interface)
            [ "$#" -ge 2 ] || { usage; exit 2; }
            target_interface=$2
            shift 2
            ;;
        --start)
            start_service=true
            shift
            ;;
        --interactive)
            interactive_setup=true
            shift
            ;;
        *)
            usage
            exit 2
            ;;
    esac
done

[ "$(id -u)" -eq 0 ] || { echo "install-popos.sh must run as root" >&2; exit 1; }
[ -f "$binary" ] || { echo "JLUDrip binary not found" >&2; exit 1; }

if ! id jludrip >/dev/null 2>&1; then
    useradd --system --user-group --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin jludrip
fi

install -o root -g root -m 0755 "$binary" /usr/local/bin/jludrip
install -d -o jludrip -g jludrip -m 0700 /etc/jludrip
install -o root -g root -m 0644 "$repo_dir/packaging/systemd/jludrip.service" /etc/systemd/system/jludrip.service

if [ -e /etc/jludrip/config.toml ]; then
    chown jludrip:jludrip /etc/jludrip/config.toml
    chmod 0600 /etc/jludrip/config.toml
else
    echo "configuration not created; install /etc/jludrip/config.toml as jludrip:jludrip mode 0600" >&2
fi

if [ "$with_hooks" = true ]; then
    [ -n "$target_interface" ] || { echo "--with-hooks requires --interface" >&2; exit 2; }
    printf '%s\n' "$target_interface" > /etc/jludrip/interface
    chown root:root /etc/jludrip/interface
    chmod 0644 /etc/jludrip/interface
    install -o root -g root -m 0755 "$repo_dir/packaging/NetworkManager/90-jludrip" /etc/NetworkManager/dispatcher.d/90-jludrip
    install -d -o root -g root -m 0755 /usr/lib/systemd/system-sleep
    install -o root -g root -m 0755 "$repo_dir/packaging/system-sleep/jludrip" /usr/lib/systemd/system-sleep/jludrip
fi

systemctl daemon-reload
if [ "$interactive_setup" = true ]; then
    /usr/local/bin/jludrip setup
fi
if [ "$start_service" = true ]; then
    [ -r /etc/jludrip/config.toml ] || { echo "refusing to start without /etc/jludrip/config.toml" >&2; exit 1; }
    systemctl enable --now jludrip.service
else
    echo "installed without starting authentication; use systemctl enable --now jludrip.service after reviewing the configuration" >&2
fi
