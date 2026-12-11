# Egress proxy for the OpenCode sandbox: Squid with a domain allowlist.
# Attached to the internal sandbox network AND a normal bridge network; the
# OpenCode containers only reach the outside world through this proxy.
FROM alpine:3.22@sha256:49340b346798875b5592e5d420241f2f9cfba5f47e62ebb1446a1b34734e898f
RUN apk add --no-cache squid tini
COPY squid.conf /etc/squid/squid.conf
COPY allowlist.d/ /etc/squid/allowlist.d/
COPY reload-allowlist.sh /usr/local/bin/reload-allowlist
COPY entrypoint.sh /usr/local/bin/proxy-entrypoint
RUN chmod +x /usr/local/bin/reload-allowlist /usr/local/bin/proxy-entrypoint \
    && mkdir -p /run/squid /etc/squid/allowlist.user.d \
    && chown squid:squid /run/squid
EXPOSE 3128
ENTRYPOINT ["/sbin/tini", "--", "/usr/local/bin/proxy-entrypoint"]
