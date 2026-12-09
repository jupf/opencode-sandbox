#!/bin/sh
set -eu
/usr/local/bin/reload-allowlist
# squid re-opens /dev/stdout|stderr after dropping to the squid user
chown squid:squid /proc/self/fd/1 /proc/self/fd/2 2>/dev/null || true
squid -k parse 2>&1 | grep -iE 'error|fatal' && exit 1 || true
exec squid -N -d 1
