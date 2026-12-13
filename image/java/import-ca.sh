#!/bin/sh
# Import corporate CAs into the JDK truststore and point the JDK at the
# sandbox egress proxy (Java ignores HTTP(S)_PROXY env vars).
set -eu
for crt in /usr/local/share/ca-certificates/corp/*.crt; do
  [ -f "$crt" ] || continue
  alias="corp-$(basename "$crt" .crt)"
  keytool -importcert -noprompt -cacerts -storepass changeit -alias "$alias" -file "$crt" >/dev/null
  echo "imported $crt into Java cacerts"
done
cat >> "$JAVA_HOME/conf/net.properties" <<'PROPS'

# --- opencode-sandbox egress proxy ---
http.proxyHost=ocbox-proxy
http.proxyPort=3128
https.proxyHost=ocbox-proxy
https.proxyPort=3128
http.nonProxyHosts=localhost|127.*|[::1]|ocbox-fetch
PROPS
