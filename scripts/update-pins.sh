#!/bin/sh
# Updates what Dependabot cannot: the downloads in image/Dockerfile that are
# pinned by version AND SHA256 (OpenCode, sqlcmd), the go line of both Go
# modules, and the pins in the CI examples (ci/).
#
#   scripts/update-pins.sh      (from the repo root; changes files in place)
#
# Rules like those of Dependabot (.github/dependabot.yml):
#   - only a release that is at least COOLDOWN_DAYS (3) days old, no
#     pre-release, no draft, tag vX.Y.Z, with the archives for amd64 and arm64,
#     and these unchanged for as long (a file of a release can be replaced)
#   - only within the current major version (a new major needs a migration;
#     the script names it, but does not take it)
#   - never a downgrade
# The hashes are computed from the downloaded archives (not taken from a
# checksum file of the same release) and must be the ones GitHub names for them.
#
# Go: the go line becomes the oldest Go release that still gets security
# fixes (the two newest minor versions are supported), when it is older.
#
# CI examples: they get the pins this repository uses itself, the actions from
# .github/workflows/ci.yml and the images from tools/Dockerfile (Dependabot
# updates those two, but does not look into ci/).
#
# Prints one line per change to stdout ("OpenCode 2.5.0 -> 2.6.6", "CI examples:
# ..."), and one per newer major version that it left out. Nothing printed: nothing to do.
# Needs curl, jq and sha256sum. GITHUB_TOKEN (optional) raises the API limit.
#
# For tests: GITHUB_API and GO_DL point to other servers.
set -eu

api=${GITHUB_API:-https://api.github.com}
godl=${GO_DL:-https://go.dev/dl/?mode=json}
cooldown=${COOLDOWN_DAYS:-3}
dockerfile=image/Dockerfile
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

cutoff=$(date -u -d "-$cooldown days" +%Y-%m-%dT%H:%M:%SZ)

gh_get() {
  if [ -n "${GITHUB_TOKEN:-}" ]; then
    curl -fsSL -H "Authorization: Bearer $GITHUB_TOKEN" -H "Accept: application/vnd.github+json" "$api/$1"
  else
    curl -fsSL -H "Accept: application/vnd.github+json" "$api/$1"
  fi
}

# arg <name>: the default value of ARG <name>=... in the Dockerfile
arg() {
  sed -n "s/^ARG $1=//p" "$dockerfile" | head -n 1
}

# set_arg <name> <value>
set_arg() {
  sed -i "s/^ARG $1=.*/ARG $1=$2/" "$dockerfile"
}

# newer <a> <b>: whether version a is higher than b
newer() {
  [ "$1" != "$2" ] && [ "$(printf '%s\n%s\n' "$1" "$2" | sort -V | tail -n 1)" = "$1" ]
}

# pick <repo> <current> <asset amd64> <asset arm64>: prints the version to
# take (empty: none); a newer major version goes to the file $tmp/major
pick() {
  repo=$1 current=$2 a1=$3 a2=$4
  major=${current%%.*}
  gh_get "repos/$repo/releases?per_page=100" > "$tmp/releases.json"
  jq -r --arg cutoff "$cutoff" --arg a1 "$a1" --arg a2 "$a2" '
    .[] | select(.draft == false and .prerelease == false)
        | select(.tag_name | test("^v[0-9]+\\.[0-9]+\\.[0-9]+$"))
        | select(.published_at <= $cutoff)
        | select([.assets[] | select(.name == $a1 or .name == $a2)
                            | select(.updated_at <= $cutoff)] | length == 2)
        | .tag_name | ltrimstr("v")' "$tmp/releases.json" | sort -V > "$tmp/ok"
  best=$(grep "^$major\." "$tmp/ok" | tail -n 1 || true)
  top=$(tail -n 1 "$tmp/ok")
  : > "$tmp/major"
  if [ -n "$top" ] && [ "${top%%.*}" != "$major" ] && newer "$top" "$current"; then
    echo "$top" > "$tmp/major"
  fi
  if [ -n "$best" ] && newer "$best" "$current"; then
    echo "$best"
  fi
}

# sha <url>: SHA256 of a download of the repo of the last pick; ends the script
# when GitHub names another one (field digest of the file)
sha() {
  curl -fsSL -o "$tmp/dl" "$1"
  got=$(sha256sum "$tmp/dl" | cut -d ' ' -f 1)
  want=$(jq -r --arg url "$1" '.[].assets[] | select(.browser_download_url == $url) | .digest' "$tmp/releases.json")
  if [ "sha256:$got" != "$want" ]; then
    echo "update-pins: $1 has sha256:$got, GitHub names ${want:-none}" >&2
    exit 1
  fi
  echo "$got"
}

# --- OpenCode ----------------------------------------------------------------
cur=$(arg OPENCODE_VERSION)
new=$(pick anomalyco/opencode "$cur" opencode-linux-x64.tar.gz opencode-linux-arm64.tar.gz)
if [ -n "$new" ]; then
  base=https://github.com/anomalyco/opencode/releases/download/v$new
  amd=$(sha "$base/opencode-linux-x64.tar.gz")
  arm=$(sha "$base/opencode-linux-arm64.tar.gz")
  set_arg OPENCODE_VERSION "$new"
  set_arg OPENCODE_SHA256_AMD64 "$amd"
  set_arg OPENCODE_SHA256_ARM64 "$arm"
  # the version in the CI examples
  sed -i "s/OPENCODE_VERSION: \"$cur\"/OPENCODE_VERSION: \"$new\"/" ci/github-actions.example.yml ci/gitlab-ci.example.yml
  sed -i "s/defaultValue: '$cur'/defaultValue: '$new'/" ci/Jenkinsfile.example
  echo "OpenCode $cur -> $new"
fi
if [ -s "$tmp/major" ]; then echo "OpenCode $(cat "$tmp/major") (new major version, not taken)"; fi

# --- sqlcmd ------------------------------------------------------------------
cur=$(arg SQLCMD_VERSION)
new=$(pick microsoft/go-sqlcmd "$cur" sqlcmd-linux-amd64.tar.bz2 sqlcmd-linux-arm64.tar.bz2)
if [ -n "$new" ]; then
  base=https://github.com/microsoft/go-sqlcmd/releases/download/v$new
  amd=$(sha "$base/sqlcmd-linux-amd64.tar.bz2")
  arm=$(sha "$base/sqlcmd-linux-arm64.tar.bz2")
  set_arg SQLCMD_VERSION "$new"
  set_arg SQLCMD_SHA256_AMD64 "$amd"
  set_arg SQLCMD_SHA256_ARM64 "$arm"
  echo "sqlcmd $cur -> $new"
fi
if [ -s "$tmp/major" ]; then echo "sqlcmd $(cat "$tmp/major") (new major version, not taken)"; fi

# --- Go ----------------------------------------------------------------------
# go.dev lists the supported releases (the two newest minor versions), newest
# first; the go line names a minor version (1.26), the oldest of the two.
oldest=$(curl -fsSL "$godl" | jq -r '[.[] | select(.stable) | .version | ltrimstr("go") | split(".")[0:2] | join(".")] | unique | sort_by(split(".") | map(tonumber)) | first')
case "$oldest" in
  1.[0-9]*) ;;
  *) echo "update-pins: no Go version from $godl" >&2; exit 1 ;;
esac
cur=$(sed -n 's/^go //p' go.mod)
if newer "$oldest" "$cur"; then
  sed -i "s/^go .*/go $oldest/" go.mod llm/go.mod
  sed -i "s/Go >= $cur/Go >= $oldest/" Makefile
  sed -i "s/Go ≥ $cur/Go ≥ $oldest/" docs/getting-started/installation.md
  echo "Go $cur -> $oldest (go line of both modules, the oldest Go with security fixes)"
fi

# --- CI examples -------------------------------------------------------------
# copy <file> <name> <pin>: the action or image <name> gets this pin, wherever
# the file uses it ("uses: ", "image: ", "name: ")
copy() {
  if [ -z "$3" ]; then echo "update-pins: no pin of $2 found" >&2; exit 1; fi
  sed -i -E "s~((uses|image|name): )$2[:@].*~\1$3~" "$1"
}
cat ci/*.example.yml > "$tmp/before"
for action in actions/checkout actions/setup-go; do
  copy ci/github-actions.example.yml "$action" "$(sed -n "s|.*uses: \($action@.*\)|\1|p" .github/workflows/ci.yml | head -n 1)"
done
for name in go docker; do
  image=$(awk -v n="$name" '$1=="FROM" && $4==n {print $2}' tools/Dockerfile)
  copy ci/gitlab-ci.example.yml "${image%%[:@]*}" "$image"
done
if ! cat ci/*.example.yml | cmp -s "$tmp/before" -; then
  echo "CI examples: the actions and images this repository uses itself"
fi
