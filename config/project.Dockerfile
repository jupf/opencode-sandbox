# check=skip=InvalidDefaultArgInFrom
# Project image: builds on the sandbox image of the variant in config.
# `ocbox` builds it on the first start and again only after a change here (or
# a new base image), and asks you before every build of a changed version.
#
# - The build runs as root; the session later runs as your user anyway.
# - Build context is this .sandbox/ folder (without config and allowlist.txt).
# - Downloads during the build do NOT go through the sandbox allowlist.
# - ocbox puts its OpenCode policy, entrypoint and command back on top, so
#   there is no point in changing /etc/opencode, ENTRYPOINT or CMD here.
ARG OCBOX_BASE
FROM ${OCBOX_BASE}

# Example: extra Debian packages
# RUN apt-get update && apt-get install -y --no-install-recommends \
#         graphviz \
#     && rm -rf /var/lib/apt/lists/*
