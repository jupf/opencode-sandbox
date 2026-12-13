#!/bin/sh
# Build Squid ACL files from the allowlists and reconfigure Squid if running.
# Lines: "example.com" (exact host), ".example.com" (host + subdomains),
# "10.1.2.3" or "10.0.0.0/8" (IP / CIDR), each on ports 80 and 443 only
# (Safe_ports in squid.conf); "example.com:4000" or "10.1.2.3:4000" = that
# host on that one port only. '#' starts a comment.
#
# Global: every *.txt in ALLOWLIST_DIRS (not their subdirectories).
# Per project: PROJECT_DIR/<key>.txt applies to the sessions in SESSION_DIR,
# one file per session with the line "<subnet> <key>" (written by ocbox on the
# host; the proxy is connected to every session network, so the client
# address names the session).
set -eu
in=${ALLOWLIST_DIRS:-/etc/squid/allowlist.d /etc/squid/allowlist.user.d}
projects=${PROJECT_DIR:-/etc/squid/allowlist.user.d/projects}
sessions=${SESSION_DIR:-/etc/squid/sessions}
out=${ALLOWLIST_OUT:-/run/squid}

# One run at a time: two sessions that start together would write the same
# files, and Squid could load a half-written one.
if command -v flock >/dev/null 2>&1; then
  exec 9>"$out/.reload.lock"
  flock 9
fi

# normalize: entries from stdin, one per line, sorted
normalize() {
  sed -e 's/#.*//' -e 's/[[:space:]]//g' | tr 'A-Z' 'a-z' | grep -v '^$' | sort -u || true
}

# split <list> <prefix>: <prefix>-domains.txt, -ips.txt, -ports.txt
split_list() {
  # host:port / ipv4:port (IPv6 entries contain several ':' and stay IPs)
  hp='^[^:]+:[0-9]+$'
  grep -E "$hp" "$1" > "$2-ports.txt" || true
  grep -vE "$hp" "$1" | grep -E '^[0-9.]+(/[0-9]+)?$|:' > "$2-ips.txt" || true
  # drop "a.example.com" when ".example.com" is present (Squid complains)
  grep -vE "$hp" "$1" | grep -vE '^[0-9.]+(/[0-9]+)?$|:' | awk '
    { d[NR]=$0; if (substr($0,1,1)==".") wild[$0]=1 }
    END {
      for (i=1;i<=NR;i++) {
        h=d[i]; skip=0; s=h; if (substr(s,1,1)==".") s=substr(s,2)
        while ((p=index(s,"."))>0) { s=substr(s,p+1); if (("." s) in wild && ("." s)!=h) { skip=1; break } }
        if (("." h) in wild) skip=1
        if (!skip) print h
      }
    }' > "$2-domains.txt" || true
}

# dstdomain always with -n (no reverse DNS lookup for URLs with an IP address,
# see squid.conf). Every dst ACL only after the port and ip_literal: for a
# URL with a host name a dst ACL makes Squid resolve that name, also when the
# request is then denied (DNS exfiltration, see squid.conf).
# port_acls <ports file> <acl prefix> [src acl]: one ACL pair per host:port
# entry; entries that are no valid host/IP or port are skipped
port_acls() {
  awk -F: -v p="$2" -v src="${3:-}" '
    $2 + 0 < 1 || $2 + 0 > 65535 { next }
    $1 ~ /^[0-9.]+(\/[0-9]+)?$/ { t = "dst"; lit = "ip_literal " }
    $1 !~ /^[0-9.]+(\/[0-9]+)?$/ { if ($1 !~ /^\.?[a-z0-9]([a-z0-9.-]*[a-z0-9])?$/) next; t = "dstdomain -n"; lit = "" }
    { n++; printf "acl %s%d %s %s\nacl %s%d_port port %d\nhttp_access allow %s%s%d_port %s%s%d\n", p, n, t, $1, p, n, $2 + 0, (src == "" ? "" : src " "), p, n, lit, p, n }
  ' "$1"
}

# --- global ---------------------------------------------------------------------
tmp=$(mktemp)
for d in $in; do cat "$d"/*.txt 2>/dev/null || true; done | normalize > "$tmp"
split_list "$tmp" "$out/allow"
port_acls "$out/allow-ports.txt" allow_hp > "$out/allow-ports.conf"
# squid refuses empty IP ACL files on some versions: keep a harmless entry
[ -s "$out/allow-ips.txt" ] || echo "192.0.2.255/32" > "$out/allow-ips.txt"

# --- per project ------------------------------------------------------------------
# project-ports.conf is included before the Safe_ports rule (src ACLs and
# host:port rules), projects.conf after it (hosts on 80/443)
rm -f "$out"/p[0-9]*-*.txt
: > "$out/project-ports.conf"
: > "$out/projects.conf"
n=0
for s in "$sessions"/*.txt; do
  [ -f "$s" ] || continue
  read -r subnet key _ < "$s" || [ -n "${subnet:-}" ] || continue
  echo "$subnet" | grep -qE '^[0-9]{1,3}(\.[0-9]{1,3}){3}/[0-9]{1,2}$' || continue
  echo "$key" | grep -qE '^[A-Za-z0-9_.-]+$' || continue
  [ -f "$projects/$key.txt" ] || continue
  normalize < "$projects/$key.txt" > "$tmp"
  [ -s "$tmp" ] || continue
  n=$((n + 1))
  p="$out/p$n"
  split_list "$tmp" "$p"
  echo "acl p${n}_src src $subnet" >> "$out/project-ports.conf"
  port_acls "$p-ports.txt" "p${n}_hp" "p${n}_src" >> "$out/project-ports.conf"
  if [ -s "$p-domains.txt" ]; then
    printf 'acl p%d_dom dstdomain -n "%s"\nhttp_access allow p%d_src p%d_dom\n' "$n" "$p-domains.txt" "$n" "$n" >> "$out/projects.conf"
  fi
  if [ -s "$p-ips.txt" ]; then
    printf 'acl p%d_ip dst "%s"\nhttp_access allow p%d_src ip_literal p%d_ip\n' "$n" "$p-ips.txt" "$n" "$n" >> "$out/projects.conf"
  fi
done
rm -f "$tmp"

echo "allowlist: $(wc -l < "$out/allow-domains.txt") domains, $(grep -vc '^192.0.2.255/32$' "$out/allow-ips.txt" || true) ip rules, $(grep -c '^acl allow_hp[0-9]* ' "$out/allow-ports.conf" || true) host:port rules, $n project session(s)"
if [ -f "$out/squid.pid" ] && kill -0 "$(cat "$out/squid.pid")" 2>/dev/null; then
  squid -k reconfigure
fi
