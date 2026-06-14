#!/bin/sh

set -eu

remove_user=false
case "${1-}" in
    "") ;;
    --remove-user) remove_user=true ;;
    *) echo "usage: $0 [--remove-user]" >&2; exit 2 ;;
esac
[ "$#" -le 1 ] || { echo "usage: $0 [--remove-user]" >&2; exit 2; }
[ "$(id -u)" -eq 0 ] || { echo "uninstall-popos.sh must run as root" >&2; exit 1; }

systemctl disable --now jludrip.service >/dev/null 2>&1 || true
rm -f /etc/systemd/system/jludrip.service
rm -f /etc/NetworkManager/dispatcher.d/90-jludrip
rm -f /usr/lib/systemd/system-sleep/jludrip
rm -f /usr/local/bin/jludrip
systemctl daemon-reload

if [ "$remove_user" = true ] && id jludrip >/dev/null 2>&1; then
    userdel jludrip
fi

echo "/etc/jludrip was preserved" >&2
