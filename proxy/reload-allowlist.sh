#!/bin/sh
# Build Squid ACL files from the allowlists and reconfigure Squid if running.
# Lines: "example.com" (exact host), ".example.com" (host + subdomains),
# "10.1.2.3" or "10.0.0.0/8" (IP / CIDR). '#' starts a comment.
set -eu
out=/run/squid
tmp=$(mktemp)
cat /etc/squid/allowlist.d/*.txt /etc/squid/allowlist.user.d/*.txt 2>/dev/null \
  | sed -e 's/#.*//' -e 's/[[:space:]]//g' | tr 'A-Z' 'a-z' | grep -v '^$' | sort -u > "$tmp" || true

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

# squid refuses empty IP ACL files on some versions: keep a harmless entry
[ -s "$out/allow-ips.txt" ] || echo "192.0.2.255/32" > "$out/allow-ips.txt"

echo "allowlist: $(wc -l < "$out/allow-domains.txt") domains, $(grep -vc '^192.0.2.255/32$' "$out/allow-ips.txt" || true) ip rules"
if [ -f "$out/squid.pid" ] && kill -0 "$(cat "$out/squid.pid")" 2>/dev/null; then
  squid -k reconfigure
fi
