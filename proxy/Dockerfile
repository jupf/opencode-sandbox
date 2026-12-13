# Egress proxy for the OpenCode sandbox: Squid with a domain allowlist.
# Attached to the internal network of every session AND a normal bridge
# network (ocbox-egress); the OpenCode containers only reach the outside world
# through this proxy.
FROM alpine:3.25@sha256:69447917796609cfd4bc55d0e4989e311549510ca3c5ee4eb768e25dce5f78bc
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
