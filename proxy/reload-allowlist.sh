#!/bin/sh
# Build Squid ACL files from the allowlists and reconfigure Squid if running.
# Lines: "example.com" (exact host), ".example.com" (host + subdomains),
# "10.1.2.3" or "10.0.0.0/8" (IP / CIDR), each on ports 80 and 443 only
# (Safe_ports in squid.conf); "example.com:4000" or "10.1.2.3:4000" = that
# host on that one port only. '#' starts a comment.
set -eu
in=${ALLOWLIST_DIRS:-/etc/squid/allowlist.d /etc/squid/allowlist.user.d}
out=${ALLOWLIST_OUT:-/run/squid}
tmp=$(mktemp)
for d in $in; do cat "$d"/*.txt 2>/dev/null || true; done \
  | sed -e 's/#.*//' -e 's/[[:space:]]//g' | tr 'A-Z' 'a-z' | grep -v '^$' | sort -u > "$tmp" || true

# host:port / ipv4:port (IPv6 entries contain several ':' and stay IPs)
hp='^[^:]+:[0-9]+$'
grep -E "$hp" "$tmp" > "$out/allow-ports.txt" || true
grep -vE "$hp" "$tmp" > "$tmp.rest" || true
mv "$tmp.rest" "$tmp"

grep -E '^[0-9.]+(/[0-9]+)?$|:' "$tmp" > "$out/allow-ips.txt" || true
grep -vE '^[0-9.]+(/[0-9]+)?$|:' "$tmp" > "$out/allow-domains.txt.new" || true

# drop "a.example.com" when ".example.com" is present (Squid complains)
awk '
  { d[NR]=$0; if (substr($0,1,1)==".") wild[$0]=1 }
  END {
    for (i=1;i<=NR;i++) {
      h=d[i]; skip=0; s=h; if (substr(s,1,1)==".") s=substr(s,2)
      while ((p=index(s,"."))>0) { s=substr(s,p+1); if (("." s) in wild && ("." s)!=h) { skip=1; break } }
      if (("." h) in wild) skip=1
      if (!skip) print h
    }
  }' "$out/allow-domains.txt.new" > "$out/allow-domains.txt"
rm -f "$tmp" "$out/allow-domains.txt.new"

# one ACL pair per host:port entry, included by squid.conf before the
# Safe_ports rule; entries that are no valid host/IP or port are skipped
awk -F: '
  $2 + 0 < 1 || $2 + 0 > 65535 { next }
  $1 ~ /^[0-9.]+(\/[0-9]+)?$/ { t = "dst" }
  $1 !~ /^[0-9.]+(\/[0-9]+)?$/ { if ($1 !~ /^\.?[a-z0-9]([a-z0-9.-]*[a-z0-9])?$/) next; t = "dstdomain" }
  { n++; printf "acl allow_hp%d %s %s\nacl allow_hp%d_port port %d\nhttp_access allow allow_hp%d allow_hp%d_port\n", n, t, $1, n, $2 + 0, n, n }
' "$out/allow-ports.txt" > "$out/allow-ports.conf"

# squid refuses empty IP ACL files on some versions: keep a harmless entry
[ -s "$out/allow-ips.txt" ] || echo "192.0.2.255/32" > "$out/allow-ips.txt"

echo "allowlist: $(wc -l < "$out/allow-domains.txt") domains, $(grep -vc '^192.0.2.255/32$' "$out/allow-ips.txt" || true) ip rules, $(grep -c '^acl allow_hp[0-9]* ' "$out/allow-ports.conf" || true) host:port rules"
if [ -f "$out/squid.pid" ] && kill -0 "$(cat "$out/squid.pid")" 2>/dev/null; then
  squid -k reconfigure
fi
