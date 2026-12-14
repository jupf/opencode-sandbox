#!/bin/sh
# Helper of the ACL tls_named (squid.conf): Squid writes the name of a TLS
# handshake (SNI) per line, "-" for a handshake without one, and reads OK
# (there is a name) or ERR.
while read -r name _; do
  case "$name" in
    "" | -) echo ERR ;;
    *) echo OK ;;
  esac
done
