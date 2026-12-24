#!/bin/sh
# Updates what Dependabot cannot: the images of registries that name no date
# of publication, the downloads in image/Dockerfile that are pinned by version
# AND SHA256 (OpenCode, sqlcmd), the go line of both Go modules, and the pins
# in the CI examples (ci/).
#
#   scripts/update-pins.sh          (from the repo root; changes files in place)
#   scripts/update-pins.sh --seen   (only notes what the registries show today)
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
# Images: Dependabot waits its three days only where the registry tells it
# when a tag was pushed, and that is Docker Hub alone. The images of other
# registries are left out there (ignore in dependabot.yml) and updated here.
# No registry gives this script a date either, so it keeps its own: the file
# SEEN_FILE says when it first saw which digest under which tag. It takes a tag
# once the tag has shown the same digest for COOLDOWN_DAYS: the highest such
# version with the same text around it (v1.66.1-noble) within the major
# version. A tag without a full version (10.0) names a line that moves, there
# only the digest changes. Without SEEN_FILE nothing is old enough, and the
# script only says what it sees.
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

only_seen=''
case "${1:-}" in
  '') ;;
  --seen) only_seen=1 ;;
  *) echo "usage: scripts/update-pins.sh [--seen]" >&2; exit 2 ;;
esac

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

# --- Images of registries without a date of publication ----------------------
# the Dockerfiles that Dependabot reads (directories in dependabot.yml)
dockerfiles="image/Dockerfile fetch/Dockerfile proxy/Dockerfile llm/Dockerfile tools/Dockerfile"
# What a tag can point to. Without this list a registry may answer with an old
# format that has another digest than the one a pull records.
types='application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json'
stamp='^[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]T[0-9][0-9]:[0-9][0-9]:[0-9][0-9]Z$'

# reg <url>: the answer of a registry to $tmp/reg, its headers to $tmp/reg.h,
# with the token for reading without an account if the registry asks for one
reg() {
  reg_curl "$1"
  if [ "$code" = 401 ] && [ -z "$token" ]; then
    ask=$(tr -d '\r' < "$tmp/reg.h" | grep -i '^www-authenticate: *bearer ' | head -n 1)
    realm=$(printf '%s\n' "$ask" | sed -n 's/.*realm="\([^"]*\)".*/\1/p')
    case "$realm" in
      https://*) ;;
      *) echo "update-pins: $1 names no place for a token" >&2; exit 1 ;;
    esac
    token=$(curl -fsSL -G "$realm" \
      --data-urlencode "service=$(printf '%s\n' "$ask" | sed -n 's/.*service="\([^"]*\)".*/\1/p')" \
      --data-urlencode "scope=$(printf '%s\n' "$ask" | sed -n 's/.*scope="\([^"]*\)".*/\1/p')" |
      jq -r '.token // .access_token // empty')
    reg_curl "$1"
  fi
  if [ "$code" != 200 ]; then
    echo "update-pins: $1 answers $code" >&2
    exit 1
  fi
}

reg_curl() {
  if [ -n "$token" ]; then
    code=$(curl -sS -o "$tmp/reg" -D "$tmp/reg.h" -w '%{http_code}' -H "Accept: $types" -H "Authorization: Bearer $token" "$1")
  else
    code=$(curl -sS -o "$tmp/reg" -D "$tmp/reg.h" -w '%{http_code}' -H "Accept: $types" "$1")
  fi
}

# header <name>: the value of a header of the last answer
header() {
  tr -d '\r' < "$tmp/reg.h" | awk -v name="$1:" 'tolower($1) == name { print $2 }' | tail -n 1
}

# tags <host> <repo>: all tags of an image to $tmp/tags, one per line
tags() {
  : > "$tmp/tags"
  url="https://$1/v2/$2/tags/list?n=1000"
  pages=0
  while [ -n "$url" ]; do
    pages=$((pages + 1))
    if [ "$pages" -gt 100 ]; then
      echo "update-pins: the list of tags of $1/$2 does not end" >&2
      exit 1
    fi
    reg "$url"
    jq -r '.tags[]?' "$tmp/reg" >> "$tmp/tags"
    # the next page, only on the same registry: the token goes along
    next=$(tr -d '\r' < "$tmp/reg.h" | sed -n 's/^[Ll]ink: *<\(\/v2\/[^>]*\)>; *rel="next".*/\1/p' | head -n 1)
    url=${next:+https://$1$next}
  done
}

# digest_of <host> <repo> <tag>: sets $d to the digest the tag points to,
# computed from the manifest; ends the script when the registry names another
digest_of() {
  reg "https://$1/v2/$2/manifests/$3"
  type=$(header content-type)
  case ", $types," in
    *", ${type%;},"*) ;;
    *) echo "update-pins: $1/$2:$3 comes as ${type:-nothing}, not as an image" >&2; exit 1 ;;
  esac
  d=sha256:$(sha256sum "$tmp/reg" | cut -d ' ' -f 1)
  want=$(header docker-content-digest)
  if [ "$d" != "$want" ]; then
    echo "update-pins: $1/$2:$3 has $d, the registry names ${want:-none}" >&2
    exit 1
  fi
}

# old_enough <time>: whether it is at least $cooldown days ago
old_enough() {
  [ "$(printf '%s\n%s\n' "$1" "$cutoff" | LC_ALL=C sort | head -n 1)" = "$1" ]
}

seen=${SEEN_FILE:-}
if [ -z "$seen" ]; then
  seen=$tmp/seen.none
  echo "update-pins: SEEN_FILE is not set, the images are only looked at" >&2
fi
if [ ! -e "$seen" ]; then : > "$seen"; fi
now=$(date -u +%Y-%m-%dT%H:%M:%SZ)
: > "$tmp/seen"

# shellcheck disable=SC2086 # the list of files
sed -n -E 's/^FROM +(--[^ ]+ +)*([^ ]+@sha256:[0-9a-f]{64})( .*)?$/\2/p' $dockerfiles | sort -u > "$tmp/pins"
while read -r pin; do
  ref=${pin%@*} digest=${pin#*@}
  # the tag follows the last colon, unless that one belongs to a port
  name=$ref tag=''
  case "${ref##*/}" in
    *:*) name=${ref%:*} tag=${ref##*:} ;;
  esac
  host=${name%%/*} repo=${name#*/}
  # A name without a registry in front is on Docker Hub, and there Dependabot
  # gets its date.
  case "$name" in
    */*) ;;
    *) continue ;;
  esac
  case "$host" in
    *.* | *:* | localhost) ;;
    *) continue ;;
  esac
  # without a tag there is nothing to ask the registry for
  if [ -z "$tag" ]; then
    echo "update-pins: $ref has no tag" >&2
    exit 1
  fi
  token=''

  # the newer versions with the same text around them, lowest first
  candidates=$tag
  : > "$tmp/major"
  version=$(printf '%s\n' "$tag" | sed -n -E 's/^[^0-9]*([0-9]+\.[0-9]+\.[0-9]+)([^0-9.].*)?$/\1/p')
  if [ -n "$version" ]; then
    before=${tag%%"$version"*}
    after=${tag#"$before$version"}
    tags "$host" "$repo"
    awk -v before="$before" -v after="$after" '
      substr($0, 1, length(before)) == before &&
      length($0) > length(before) + length(after) &&
      substr($0, length($0) - length(after) + 1) == after {
        v = substr($0, length(before) + 1, length($0) - length(before) - length(after))
        if (v ~ /^[0-9]+\.[0-9]+\.[0-9]+$/) print v
      }' "$tmp/tags" | sort -V > "$tmp/versions"
    while read -r v; do
      if ! newer "$v" "$version"; then continue; fi
      if [ "${v%%.*}" = "${version%%.*}" ]; then
        candidates="$candidates $before$v$after"
      else
        echo "$before$v$after" > "$tmp/major"
      fi
    done < "$tmp/versions"
  fi

  # The highest of them that has shown the same digest for long enough. A tag
  # that was pushed again starts to wait again.
  take='' takedigest=''
  for t in $candidates; do
    digest_of "$host" "$repo" "$t"
    first=$(awk -v ref="$name:$t" -v d="$d" '$1 == ref && $2 == d { print $3; exit }' "$seen")
    if ! printf '%s\n' "$first" | grep -q "$stamp"; then first=$now; fi
    echo "$name:$t $d $first" >> "$tmp/seen"
    if old_enough "$first"; then
      take=$t takedigest=$d
    elif [ "$t@$d" != "$tag@$digest" ]; then
      echo "update-pins: $repo:$t waits, first seen $first" >&2
    fi
  done
  if [ -n "$only_seen" ]; then continue; fi

  if [ -n "$take" ] && [ "$take@$takedigest" != "$tag@$digest" ]; then
    # shellcheck disable=SC2086 # the list of files
    sed -i "s|$(printf '%s\n' "$pin" | sed 's/[.[\*^$]/\\&/g')|$name:$take@$takedigest|g" $dockerfiles
    if [ "$take" != "$tag" ]; then
      echo "$repo $tag -> $take"
    else
      echo "$repo:$tag $(printf '%s' "${digest#sha256:}" | cut -c 1-12) -> $(printf '%s' "${takedigest#sha256:}" | cut -c 1-12)"
    fi
  fi
  if [ -s "$tmp/major" ]; then echo "$repo $(cat "$tmp/major") (new major version, not taken)"; fi
done < "$tmp/pins"
LC_ALL=C sort -u "$tmp/seen" > "$tmp/seen.sorted"
cp "$tmp/seen.sorted" "$seen"
if [ -n "$only_seen" ]; then exit 0; fi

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
