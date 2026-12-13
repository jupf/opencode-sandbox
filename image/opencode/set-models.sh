#!/bin/sh
# Puts the models into the managed OpenCode config at image build time.
#
#   set-models.sh <config> <models dir>
#
# <models dir>/models.jsonc (from image/opencode/models.jsonc, git-ignored)
# or, if missing, models.example.jsonc replaces everything between the
# ">>> models" and "<<< models" comment lines of the config, as the "models"
# map of the selfhosted provider (1:1, see models.example.jsonc).
#
#   LLM_DEFAULT_MODEL  key of the default model; required with models.jsonc
#                      (`ocbox build` passes the first key if build.conf has none)
#
# `ocbox build` validates models.jsonc properly (JSON, keys) before the build;
# this script only does cheap checks for CI builds.
set -eu
cfg=$1
dir=$2
default=${LLM_DEFAULT_MODEL:-}

models=$dir/models.jsonc
if [ ! -f "$models" ]; then
  models=$dir/models.example.jsonc
  default=${default:-coder}
elif [ -z "$default" ]; then
  echo "models.jsonc needs LLM_DEFAULT_MODEL (build.conf / build arg)" >&2
  exit 1
fi
if ! printf '%s\n' "$default" | grep -Eq '^[A-Za-z0-9_.-]+$'; then
  echo "LLM_DEFAULT_MODEL: invalid key $default" >&2
  exit 1
fi
if ! grep -Eq "^[[:space:]]*\"$default\"[[:space:]]*:" "$models"; then
  echo "LLM_DEFAULT_MODEL=$default is not a key in $(basename "$models")" >&2
  exit 1
fi

awk -v f="$models" '
  />>> models/ {
    print "      \"models\":"
    while ((getline l < f) > 0) print "      " l
    close(f); skip = 1; next
  }
  /<<< models/ { skip = 0; next }
  skip { next }
  { print }' "$cfg" > "$cfg.new"
mv "$cfg.new" "$cfg"

sed -i "s#^\(  \"model\": \"selfhosted/\)[^\"]*\"#\1$default\"#" "$cfg"
grep -q "\"model\": \"selfhosted/$default\"" "$cfg"
