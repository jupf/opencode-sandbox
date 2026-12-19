#!/bin/sh
set -eu
# the addresses of the computer itself are looked up anew at every start
# (reload-allowlist, host_addrs)
rm -f /run/squid/host-addrs.txt
/usr/local/bin/reload-allowlist
# The ssl-bump port (squid.conf) needs a certificate to read TLS names, and
# without one Squid would tunnel every CONNECT unchecked. It is never sent to
# a client: a new one at every start, the key stays in this container.
(umask 077 && openssl req -x509 -newkey rsa:2048 -nodes -days 3650 -subj "/CN=ocbox-proxy" \
  -keyout /run/squid/tls.pem -out /run/squid/tls.pem 2>/dev/null)
chown squid:squid /run/squid/tls.pem
# squid re-opens /dev/stdout|stderr after dropping to the squid user
chown squid:squid /proc/self/fd/1 /proc/self/fd/2 2>/dev/null || true
squid -k parse 2>&1 | grep -iE 'error|fatal' && exit 1 || true
exec squid -N -d 1
