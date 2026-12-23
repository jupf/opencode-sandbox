#!/bin/sh
# Build Squid ACL files from the allowlists and reconfigure Squid if running.
# Lines: "example.com" (exact host), ".example.com" (host + subdomains),
# "10.1.2.3" or "10.0.0.0/8" (IP / CIDR), each on ports 80 and 443 only
# (Safe_ports in squid.conf); "example.com:4000" or "10.1.2.3:4000" = that
# host on that one port only. '#' starts a comment.
#
# Global: every *.txt in ALLOWLIST_DIRS (not their subdirectories).
# Per project: PROJECT_DIR/<key>.txt applies to the sessions in SESSION_DIR,
# one file per session with the line "<subnet> <key> [<ip>,<ip>,...]" (written
# by ocbox on the host; the proxy is connected to every session network, so
# the client address names the session). The addresses are those of proxy,
# fetcher and LLM gateway in that network: they are not the sandbox, and the
# proxy serves them nothing (infra-ips.txt, "acl infra" in squid.conf).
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

# valid_ips: what Squid can read as an address or network. An entry made of
# digits and dots that is none ("999.1.1.1", "10.0.0.0/99") is dropped:
# Squid ends itself over such a line, for every session. IPv6 entries pass
# as they are (the check before the reconfigure below catches a bad one).
valid_ips() {
  awk '
    /:/ { print; next }
    {
      n = split($0, parts, "/")
      if (n > 2 || (n == 2 && (parts[2] !~ /^[0-9]+$/ || parts[2] + 0 > 32))) next
      if (split(parts[1], o, ".") != 4) next
      for (i = 1; i <= 4; i++) if (o[i] !~ /^[0-9]+$/ || length(o[i]) > 3 || o[i] + 0 > 255) next
      print
    }'
}

# split <list> <prefix>: <prefix>-domains.txt, -ips.txt, -ports.txt
split_list() {
  # host:port / ipv4:port (IPv6 entries contain several ':' and stay IPs)
  hp='^[^:]+:[0-9]+$'
  grep -E "$hp" "$1" > "$2-ports.txt" || true
  grep -vE "$hp" "$1" | grep -E '^[0-9.]+(/[0-9]+)?$|:' | valid_ips > "$2-ips.txt" || true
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
# Every allow rule also asks for the address it would connect to
# (blocked_dst, blocked_http in squid.conf), as its last condition before
# the mark: only a name that passed the list is resolved.
# Every http_access rule marks the transaction (mark_allowed) and has an
# ssl_bump twin with the same ACLs for the name in the TLS handshake of a
# CONNECT, see "TLS name" in squid.conf.
# port_acls <ports file> <acl prefix> [src acl]: the ACLs and the rule pair
# per host:port entry; entries that are no valid host/IP or port are skipped
port_acls() {
  awk -F: -v p="$2" -v src="${3:-}" '
    function ok4(s,    n, parts, o, i) {
      n = split(s, parts, "/")
      if (n > 2 || (n == 2 && (parts[2] !~ /^[0-9]+$/ || parts[2] + 0 > 32))) return 0
      if (split(parts[1], o, ".") != 4) return 0
      for (i = 1; i <= 4; i++) if (o[i] !~ /^[0-9]+$/ || length(o[i]) > 3 || o[i] + 0 > 255) return 0
      return 1
    }
    $2 + 0 < 1 || $2 + 0 > 65535 { next }
    $1 ~ /^[0-9.]+(\/[0-9]+)?$/ { if (!ok4($1)) next; ip = 1 }
    $1 !~ /^[0-9.]+(\/[0-9]+)?$/ { if ($1 !~ /^\.?[a-z0-9]([a-z0-9.-]*[a-z0-9])?$/) next; ip = 0 }
    {
      n++
      a = p n
      when = (src == "" ? "" : src " ") a "_port"
      printf "acl %s_port port %d\n", a, $2 + 0
      if (ip) {
        printf "acl %s dst %s\n", a, $1
        printf "http_access allow %s ip_literal %s !blocked_dst mark_allowed\n", when, a
        printf "ssl_bump splice tls_step2 %s ip_literal %s\n", when, a
      } else {
        printf "acl %s dstdomain -n %s\nacl %s_name ssl::server_name --client-requested %s\n", a, $1, a, $1
        printf "http_access allow %s %s !blocked_http mark_allowed\n", when, a
        printf "ssl_bump splice tls_step2 %s %s_name tls_named !blocked_dst\n", when, a
      }
    }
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
# project-ports.conf holds the src ACLs and the host:port rules, projects.conf
# the hosts on 80/443 (after the global ones)
rm -f "$out"/p[0-9]*-*.txt
: > "$out/project-ports.conf"
: > "$out/projects.conf"
: > "$out/infra-ips.new"
n=0
for s in "$sessions"/*.txt; do
  [ -f "$s" ] || continue
  subnet="" key="" infra=""
  read -r subnet key infra _ < "$s" || [ -n "${subnet:-}" ] || continue
  echo "$subnet" | grep -qE '^[0-9]{1,3}(\.[0-9]{1,3}){3}/[0-9]{1,2}$' || continue
  # before anything that skips this session: the addresses count for a
  # session without a project list too
  echo "${infra:-}" | tr ',' '\n' | grep -E '^[0-9]{1,3}(\.[0-9]{1,3}){3}$' >> "$out/infra-ips.new" || true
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
    {
      printf 'acl p%d_dom dstdomain -n "%s"\n' "$n" "$p-domains.txt"
      printf 'acl p%d_name ssl::server_name --client-requested "%s"\n' "$n" "$p-domains.txt"
      printf 'http_access allow p%d_src Safe_ports p%d_dom !blocked_http mark_allowed\n' "$n" "$n"
      printf 'ssl_bump splice tls_step2 p%d_src Safe_ports p%d_name tls_named !blocked_dst\n' "$n" "$n"
    } >> "$out/projects.conf"
  fi
  if [ -s "$p-ips.txt" ]; then
    {
      printf 'acl p%d_ip dst "%s"\n' "$n" "$p-ips.txt"
      printf 'http_access allow p%d_src Safe_ports ip_literal p%d_ip !blocked_dst mark_allowed\n' "$n" "$n"
      printf 'ssl_bump splice tls_step2 p%d_src Safe_ports ip_literal p%d_ip\n' "$n" "$n"
    } >> "$out/projects.conf"
  fi
done
rm -f "$tmp"
# squid refuses empty IP ACL files on some versions: keep a harmless entry
[ -s "$out/infra-ips.new" ] || echo "192.0.2.255/32" > "$out/infra-ips.new"
sort -u "$out/infra-ips.new" > "$out/infra-ips.txt"
rm -f "$out/infra-ips.new"

# --- addresses the proxy never connects to ----------------------------------------
# Loopback, "this host" and link-local, metadata endpoints, and every network
# this container is attached to right now, IPv4 and IPv6: the session
# networks and ocbox-egress (squid.conf, blocked_dst). ocbox connects the
# proxy to a session network before it calls this script, so the route is
# there. Routes through a gateway (default) and those of the loopback device
# are not such networks.
# OWN_NETS (a list, may be empty) stands in for the routes in tests.
own_nets() {
  if [ -n "${OWN_NETS+set}" ]; then
    # shellcheck disable=SC2086
    [ -z "$OWN_NETS" ] || printf '%s\n' $OWN_NETS
    return
  fi
  command -v ip >/dev/null 2>&1 || { echo "reload-allowlist: the command 'ip' is missing, cannot tell which networks this container is attached to" >&2; return 1; }
  { ip -4 route show; ip -6 route show 2>/dev/null || true; } | awk '
    $1 == "default" || / via / || / dev lo( |$)/ || $1 ~ /^fe80:/ { next }
    $1 ~ /^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+(\/[0-9]+)?$/ || $1 ~ /^[0-9a-f:]*:[0-9a-f:]*(\/[0-9]+)?$/ { print $1 }'
}
nets=$(own_nets)

# The computer docker runs on, by the names it has in a container
# (this_computer in squid.conf refuses the names themselves). With Docker
# Desktop host.docker.internal is an address in the network of docker's
# virtual machine, and what connects there arrives at localhost of the
# computer: for the proxy it is another loopback. Another allowlisted name
# could point at that address, so it is blocked as an address too.
# Looked up once per start of the container (the entrypoint removes the
# file): docker answers for its own names itself and at once. Where it does
# not know them (docker without a virtual machine), the question goes to
# the DNS server, the answer is "no such name" and nothing is added; it
# ends after three seconds at the latest.
# HOST_ADDRS (a list, may be empty) stands in for the lookup in tests.
host_names="host.docker.internal gateway.docker.internal kubernetes.docker.internal host.containers.internal host.lima.internal host.rancher-desktop.internal"
if [ -z "${HOST_ADDRS+set}" ] && [ ! -f "$out/host-addrs.txt" ]; then
  : > "$out/host-addrs.new"
  if command -v getent >/dev/null 2>&1 && command -v timeout >/dev/null 2>&1; then
    (
      for name in $host_names; do
        timeout 3 getent ahosts "$name" 2>/dev/null | awk '{ print $1 }' &
      done
      wait
    ) > "$out/host-addrs.new" || true
  fi
  mv "$out/host-addrs.new" "$out/host-addrs.txt"
  # once per start, for `docker logs`
  [ ! -s "$out/host-addrs.txt" ] || echo "this computer as containers see it: $(sort -u "$out/host-addrs.txt" | tr '\n' ' ')– the proxy never connects there"
fi
# only what Squid can read as an address reaches its list
host_addrs() {
  if [ -n "${HOST_ADDRS+set}" ]; then
    # shellcheck disable=SC2086
    [ -z "$HOST_ADDRS" ] || printf '%s\n' $HOST_ADDRS
  else
    cat "$out/host-addrs.txt"
  fi | grep -E '^[0-9a-f:.]+$' | valid_ips | sort -u || true
}
hosts=$(host_addrs)
{
  printf '%s\n' 127.0.0.0/8 0.0.0.0/8 169.254.0.0/16 ::1/128 ::/128 fe80::/10
  # metadata endpoints of cloud machines outside of link-local: AWS, Google
  # Cloud, Oracle Cloud
  printf '%s\n' fd00:ec2::254 fd20:ce::254 fd00:c1::a9fe:a9fe
  [ -z "$nets" ] || printf '%s\n' "$nets"
  [ -z "$hosts" ] || printf '%s\n' "$hosts"
} | sort -u > "$out/blocked-dst.new"
mv "$out/blocked-dst.new" "$out/blocked-dst.txt"

echo "allowlist: $(wc -l < "$out/allow-domains.txt") domains, $(grep -vc '^192.0.2.255/32$' "$out/allow-ips.txt" || true) ip rules, $(grep -c '^acl allow_hp[0-9]* ' "$out/allow-ports.conf" || true) host:port rules, $n project session(s)"
if [ -f "$out/squid.pid" ] && kill -0 "$(cat "$out/squid.pid")" 2>/dev/null; then
  # A list Squid cannot read must not reach the running Squid: it would end
  # itself, and with it the network of every session. It keeps what it has.
  # SQUID_CONF: the config of the Squid under test (scripts/test-proxy.sh).
  conf=${SQUID_CONF:-/etc/squid/squid.conf}
  if ! problem=$(squid -f "$conf" -k parse 2>&1); then
    echo "reload-allowlist: Squid cannot read the new lists, nothing changed:" >&2
    echo "$problem" | grep -iE 'error|fatal|bungled' >&2 || true
    exit 1
  fi
  squid -f "$conf" -k reconfigure
fi
