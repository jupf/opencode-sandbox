#!/bin/sh
# Sets the models of the managed OpenCode config at image build time.
#
#   LLM_MODELS         key=modelID[@context/output],...   e.g.
#                      coder=Qwen/Qwen3-Coder-30B-A3B-Instruct@131072/16384,fast=qwen2.5-coder:7b
#   LLM_DEFAULT_MODEL  key of the default model (default: the first one)
#
# Both empty: the config stays as it is (example model). The models block
# sits between the ">>> models" and "<<< models" comment lines of the config.
set -eu
cfg=$1
models=${LLM_MODELS:-}
default=${LLM_DEFAULT_MODEL:-}

if [ -n "$models" ]; then
  item='[A-Za-z0-9_.-]+=[A-Za-z0-9._:/+-]+(@[0-9]+/[0-9]+)?'
  if ! printf '%s\n' "$models" | grep -Eq "^$item(,$item)*\$"; then
    echo "LLM_MODELS must look like key=modelID[@context/output],... (got: $models)" >&2
    exit 1
  fi
  default=${default:-${models%%=*}}
  case ",$models" in
    *",$default="*) ;;
    *) echo "LLM_DEFAULT_MODEL=$default is not a key of LLM_MODELS" >&2; exit 1 ;;
  esac
  json=$(printf '%s\n' "$models" | awk -F, '{
    for (i = 1; i <= NF; i++) {
      k = substr($i, 1, index($i, "=") - 1); v = substr($i, index($i, "=") + 1); lim = ""
      p = index(v, "@")
      if (p) { split(substr(v, p + 1), l, "/"); v = substr(v, 1, p - 1)
               lim = sprintf(", \"limit\": { \"context\": %d, \"output\": %d }", l[1], l[2]) }
      printf "%s\"%s\": { \"modelID\": \"%s\", \"name\": \"%s\"%s }", (i > 1 ? ", " : ""), k, v, v, lim
    }
  }')
  awk -v m="$json" '
    />>> models/ { print "      \"models\": { " m " }"; skip = 1; next }
    /<<< models/ { skip = 0; next }
    skip { next }
    { print }' "$cfg" > "$cfg.new"
  mv "$cfg.new" "$cfg"
fi

if [ -n "$default" ]; then
  if ! printf '%s\n' "$default" | grep -Eq '^[A-Za-z0-9_.-]+$'; then
    echo "LLM_DEFAULT_MODEL: invalid key $default" >&2
    exit 1
  fi
  sed -i "s#^\(  \"model\": \"selfhosted/\)[^\"]*\"#\1$default\"#" "$cfg"
fi
grep -q '"model": "selfhosted/' "$cfg"
