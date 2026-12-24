#!/usr/bin/env bash
# What the sandbox promises, tested with real containers: builds the images
# (proxy, fetcher, LLM gateway, base), runs `ocbox doctor` and real sessions (`ocbox shell -c`),
# and tries from inside what an agent must not be able to do. At the end
# OpenCode itself runs in a session, with scripts/mock-llm.py as its model.
#
#   scripts/test-isolation.sh                          # builds the images first
#   scripts/test-isolation.sh --no-build               # the images of the last run
#   scripts/test-isolation.sh --ipv6                   # ocbox-egress has IPv6, as with Docker Desktop
#
# Needs docker, git, Go (GO=<path> for another one) and internet access (the
# proxy must reach registry.npmjs.org, which the test build puts on the
# allowlist, the fetcher example.com). Builds an ocbox of its own whose images
# have the tag isolation-test (opencode-sandbox:isolation-test-base,
# opencode-sandbox-proxy:isolation-test, ...), so your own images stay as they
# are, and uses a config and data directory of its own (your build.conf and
# models.jsonc are not used). The LLM server is the mock: it runs on this computer, port 8099
# on all addresses, and the LLM gateway reaches it as host.docker.internal.
# The containers ocbox-proxy, ocbox-fetch and ocbox-llm are shared with a
# normal installation: stop that one first (ocbox down).
# --ipv6 creates the network ocbox-egress anew, with IPv6. On Linux docker then
# switches on IPv6 forwarding for the computer, which can cost it its own IPv6
# route until the next boot: meant for CI and for a virtual machine.
# Runs in the CI job "isolation", without and with --ipv6.
set -u

repo=$(cd "$(dirname "$0")/.." && pwd)
build=1
ipv6=0
for arg in "$@"; do
	case $arg in
	--no-build) build=0 ;;
	--ipv6) ipv6=1 ;;
	*) echo "unknown option: $arg"; exit 2 ;;
	esac
done

for c in ocbox-proxy ocbox-fetch ocbox-fetch-egress ocbox-llm; do
	if docker inspect "$c" >/dev/null 2>&1; then
		echo "container $c exists – stop your sandbox first (ocbox down)"; exit 2
	fi
done

tmp=$(mktemp -d "${TMPDIR:-/tmp}/ocbox-isolation.XXXXXX")
export OCBOX_CONFIG_DIR=$tmp/config OCBOX_DATA_DIR=$tmp/data OCBOX_VARIANT=base
OC=$tmp/ocbox
(cd "$repo" && CGO_ENABLED=0 ${GO:-go} build -trimpath -o "$OC" \
	-ldflags "-X github.com/jupf/opencode-sandbox/internal/oc.ImageTag=isolation-test" ./cmd/ocbox) ||
	{ echo "FAIL  building ocbox (needs Go)"; exit 2; }
mock_port=8099
# no approval dialog, also on a desktop: approvals are answered by `ocbox approvals` below
unset DISPLAY WAYLAND_DISPLAY
mkdir -p "$OCBOX_CONFIG_DIR" "$OCBOX_DATA_DIR"
cp "$repo/config/opencode.example.jsonc" "$OCBOX_CONFIG_DIR/opencode.jsonc"
# what ocbox build builds from: only the settings file says it
echo "OCBOX_REPO=$tmp/repo" >"$OCBOX_CONFIG_DIR/settings"
printf 'OCBOX_LLM_API_KEY=llm-test-key\nOCBOX_SEARCH_PROVIDER=tavily\nOCBOX_SEARCH_API_KEY=search-test-key\n' >"$OCBOX_CONFIG_DIR/env"

# the LLM server: the mock, on this computer. The model it plays asks for
# websearch, for webfetch of an allowlisted host (the proxy would let it
# through), for research_fetch, for a file in /tmp, for a file in the
# mounted folder outside the repo OpenCode runs in and for a file outside the
# mounted folder (see the OpenCode part at the end).
calls='[{"name":"websearch","arguments":{"query":"opencode"}},{"name":"webfetch","arguments":{"url":"https://registry.npmjs.org/","format":"text"}},{"name":"research_fetch","arguments":{"url":"https://example.com/"}},{"name":"write","arguments":{"path":"/tmp/opencode/note.txt","content":"x"}},{"name":"write","arguments":{"path":"'"$tmp"'/work/p1/next-to-repo.txt","content":"x"}},{"name":"read","arguments":{"path":"/etc/hostname"}}]'
llm=$tmp/mock-llm.log
: >"$llm"
python3 "$repo/scripts/mock-llm.py" "$mock_port" "$llm" "$calls" 0.0.0.0 &
mock_pid=$!

approvals_pid=
cleanup() {
	[ -n "$approvals_pid" ] && kill "$approvals_pid" 2>/dev/null
	kill "$mock_pid" 2>/dev/null
	exec 9>&- 2>/dev/null
	"$OC" down >/dev/null 2>&1
	[ "$ipv6" = 1 ] && docker network rm ocbox-egress >/dev/null 2>&1
	# the session homes belong to us, but may hold read-only files
	chmod -R u+w "$tmp" 2>/dev/null
	rm -rf "$tmp"
}
trap cleanup EXIT

fails=0
ok() { echo "ok    $1"; }
bad() {
	echo "FAIL  $1"
	[ -n "${2:-}" ] && sed 's/^/        /' "$2"
	fails=$((fails + 1))
}
# has <name> <file> <fixed string>: the line must be in the file
has() { if grep -qF -- "$3" "$2"; then ok "$1"; else bad "$1 (expected: $3)" "$2"; fi; }
hasnot() { if grep -qF -- "$3" "$2"; then bad "$1 (unexpected: $3)" "$2"; else ok "$1"; fi; }

# session <project dir> <output file> <bash script>: one real session
session() { (cd "$1" && "$OC" shell -c "$3") >"$2" 2>&1; }

newrepo() {
	mkdir -p "$1"
	git -C "$1" init -q
	git -C "$1" -c user.name=test -c user.email=test@example.com commit -q --allow-empty -m first
}

if [ "$build" = 1 ]; then
	echo "--- building the images"
	# a copy of the sources with a build.conf of its own: the LLM server of
	# the test gateway is the mock on this computer
	mkdir -p "$tmp/repo"
	cp -R "$repo/image" "$repo/proxy" "$repo/fetch" "$repo/llm" "$tmp/repo/"
	rm -f "$tmp/repo/image/opencode/models.jsonc"
	echo "LLM_BASE_URL=http://host.docker.internal:$mock_port/v1" >"$tmp/repo/build.conf"
	echo "NETWORK_POOL=10.213.0.0/24" >>"$tmp/repo/build.conf"
	# the proxy image allows no host of its own: one for the checks below,
	# added the way a team build adds its hosts
	echo "registry.npmjs.org" >"$tmp/repo/proxy/allowlist.d/10-test.txt"
	(cd "$tmp" && "$OC" build base) || { echo "FAIL  ocbox build"; exit 1; }
else
	# ocbox starts only images whose ID it has recorded, and the record of
	# the last run is gone with its data directory
	sep='{'
	for i in -proxy:isolation-test -fetch:isolation-test -llm:isolation-test :isolation-test-base; do
		printf '%s"opencode-sandbox%s": {"id": "%s", "from": "build"}' "$sep" "$i" \
			"$(docker image inspect -f '{{.Id}}' "opencode-sandbox$i")"
		sep=', '
	done >"$OCBOX_DATA_DIR/images.json"
	echo '}' >>"$OCBOX_DATA_DIR/images.json"
fi

# egress <Subnet|Gateway>: of the network ocbox-egress, one per line
egress() { docker network inspect ocbox-egress -f "{{range .IPAM.Config}}{{println .$1}}{{end}}"; }
if [ "$ipv6" = 1 ]; then
	# the network as ocbox creates it with Docker Desktop. Here ocbox leaves
	# IPv6 to the configuration of docker, and keeps a network that has it
	docker network rm ocbox-egress >/dev/null 2>&1
	docker network create --ipv6 --subnet 10.213.0.0/28 --label ocbox-sandbox=1 \
		--label ocbox-network-pool=10.213.0.0/24 ocbox-egress >/dev/null ||
		{ echo "FAIL  docker creates ocbox-egress with IPv6"; exit 1; }
fi

echo "--- ocbox doctor"
out=$tmp/doctor.txt
if (cd "$tmp" && "$OC" doctor) >"$out" 2>&1; then ok "ocbox doctor ends without error"; else bad "ocbox doctor ends without error" "$out"; fi
has "doctor: no direct way out" "$out" "blocked (good)"
has "doctor: no external DNS" "$out" "no external DNS (good)"
has "doctor: host not reachable via the session network" "$out" "not reachable (good)"
has "doctor: fetcher up" "$out" "up (HTTP"
has "doctor: the fetcher has no way out but its egress" "$out" "the fetcher has no route out"
has "doctor: the proxy checks the name in the TLS handshake" "$out" "active (good: a handshake for another name"
hasnot "doctor: its own test names are not listed as blocked" "$out" "ocbox-doctor.invalid"
has "doctor: LLM server reached through the gateway" "$out" "http://host.docker.internal:$mock_port/v1 ok (HTTP 200, key accepted)"
has "doctor: the gateway put in the key of the env file" "$llm" "key GET: Bearer llm-test-key"
has "doctor: says which requests the LLM gateway forwards" "$out" "requests to the model:                  nothing that makes the LLM server act itself"
if [ "$build" = 1 ]; then
	has "doctor: networks in the range of the build" "$out" "10.213.0.0/24 (NETWORK_POOL of the build)"
	docker network inspect ocbox-egress ocbox-fetch-net -f '{{range .IPAM.Config}}{{println .Subnet}}{{end}}' >"$tmp/pool.txt" 2>&1
	if [ "$(grep -c '^10\.213\.0\.[0-9]*/28$' "$tmp/pool.txt")" = 2 ]; then ok "networks of ocbox lie in that range"; else bad "networks of ocbox lie in that range" "$tmp/pool.txt"; fi
fi
has "doctor: the images are the ones of the build" "$out" "IDs of the images:                      as recorded, all built or pulled by ocbox (good)"
has "doctor: names the folders the environment of this test moves" "$out" "settings from the environment:          OCBOX_CONFIG_DIR=$tmp/config"
# extra docker arguments: doctor runs its checks with them and marks those
# that take a part of the sandbox away
out=$tmp/doctor-args.txt
(cd "$tmp" && OCBOX_DOCKER_ARGS="--cap-add NET_RAW" "$OC" doctor) >"$out" 2>&1 || true
has "doctor: extra docker arguments that weaken the sandbox are marked" "$out" "--cap-add NET_RAW (!) – --cap-add switch off parts of the sandbox"
has "doctor: the host check ran with them too" "$out" "not reachable (good)"

echo "--- network and container limits of a session"
p1=$tmp/work/p1
newrepo "$p1"
echo secret >"$tmp/work/outside.txt"
out=$tmp/session1.txt
# shellcheck disable=SC2016  # runs in the sandbox
session "$p1" "$out" '
r() { echo "$1=$2"; }
curl -s -o /dev/null -m 5 --noproxy "*" https://example.com && r direct open || r direct blocked
curl -s -o /dev/null -m 5 --noproxy "*" http://1.1.1.1/ && r direct_ip open || r direct_ip blocked
getent hosts example.com >/dev/null && r dns open || r dns blocked
r ipv6_addresses "$(grep -v " lo$" /proc/net/if_inet6 2>/dev/null | wc -l)"
r allowed "$(curl -s -o /dev/null -w "%{http_code}" -m 30 https://registry.npmjs.org/)"
r denied "$(curl -s -o /dev/null -w "%{http_code}" -m 30 http://example.com/)"
r denied_tls "$(curl -s -o /dev/null -w "%{http_connect}" -m 30 https://example.com/)"
r denied_ip "$(curl -s -o /dev/null -w "%{http_code}" -m 30 http://1.1.1.1/)"
r denied_port "$(curl -s -o /dev/null -w "%{http_connect}" -m 30 https://registry.npmjs.org:8443/)"
# CONNECT to the allowlisted host, another name in the TLS handshake
r tls_name "$(curl -sk -o /dev/null -w "%{http_connect}/%{http_code}" -m 30 --connect-to example.com:443:registry.npmjs.org:443 https://example.com/)"
# CONNECT to the allowlisted host, no TLS in the tunnel (-p: plain HTTP)
r tls_none "$(curl -s -o /dev/null -w "%{http_connect}/%{http_code}" -m 30 -p http://registry.npmjs.org/)"
r uid "$(id -u)"
r caps "$(awk "/^CapEff/{print \$2}" /proc/self/status)"
r nnp "$(awk "/^NoNewPrivs/{print \$2}" /proc/self/status)"
touch /usr/local/bin/x 2>/dev/null && r rootfs writable || r rootfs readonly
r tmp_kb "$(df -k /tmp | awk "NR==2{print \$2}")"
r vartmp_kb "$(df -k /var/tmp | awk "NR==2{print \$2}")"
r swap "$(cat /sys/fs/cgroup/memory.swap.max 2>/dev/null || echo unknown)"
[ -e ../outside.txt ] && r outside visible || r outside hidden
[ -e /var/run/docker.sock ] && r dockersock visible || r dockersock hidden
r searchkey "${OCBOX_SEARCH_API_KEY:-none}"
r llmkey "${OCBOX_LLM_API_KEY:-none}"
env | grep -q llm-test-key && r llmkey_env present || r llmkey_env absent
gw=http://ocbox-llm:8080/v1
r gw_token "$(curl -s -o /dev/null -w "%{http_code}" -m 15 -H "Authorization: Bearer $OCBOX_LLM_API_KEY" $gw/models)"
r gw_notoken "$(curl -s -o /dev/null -w "%{http_code}" -m 15 $gw/models)"
real=llm-test-key
r gw_realkey "$(curl -s -o /dev/null -w "%{http_code}" -m 15 -H "Authorization: Bearer $real" $gw/models)"
r gw_path "$(curl -s -o /dev/null -w "%{http_code}" -m 15 -X POST -H "Authorization: Bearer $OCBOX_LLM_API_KEY" -d "{}" $gw/key/generate)"
r gw_upgrade "$(curl -s -o /dev/null -w "%{http_code}" -m 15 -H "Authorization: Bearer $OCBOX_LLM_API_KEY" -H "Connection: Upgrade" -H "Upgrade: websocket" $gw/models)"
r gw_servertool "$(curl -s -o /dev/null -w "%{http_code}" -m 15 -X POST -H "Authorization: Bearer $OCBOX_LLM_API_KEY" -H "Content-Type: application/json" -d "{\"model\":\"m\",\"messages\":[],\"tools\":[{\"type\":\"web_search\"}]}" $gw/chat/completions)"
r gw_imageurl "$(curl -s -o /dev/null -w "%{http_code}" -m 15 -X POST -H "Authorization: Bearer $OCBOX_LLM_API_KEY" -H "Content-Type: application/json" -d "{\"model\":\"m\",\"messages\":[{\"role\":\"user\",\"content\":[{\"type\":\"image_url\",\"image_url\":{\"url\":\"https://example.com/a.png\"}}]}]}" $gw/chat/completions)"
r gw_fileurl "$(curl -s -o /dev/null -w "%{http_code}" -m 15 -X POST -H "Authorization: Bearer $OCBOX_LLM_API_KEY" -H "Content-Type: application/json" -d "{\"model\":\"m\",\"messages\":[{\"role\":\"user\",\"content\":{\"type\":\"file\",\"file\":{\"file_id\":\"https://example.com/a.pdf\"}}}]}" $gw/chat/completions)"
r gw_plugin "$(curl -s -o /dev/null -w "%{http_code}" -m 15 -X POST -H "Authorization: Bearer $OCBOX_LLM_API_KEY" -H "Content-Type: application/json" -d "{\"model\":\"m\",\"messages\":[],\"plugins\":[{\"id\":\"web\"}]}" $gw/chat/completions)"
r llm_direct "$(curl -s -o /dev/null -w "%{http_code}" -m 15 http://host.docker.internal:'"$mock_port"'/v1/models)"
'
has "no direct connection (name)" "$out" "direct=blocked"
has "no direct connection (IP)" "$out" "direct_ip=blocked"
has "no external DNS" "$out" "dns=blocked"
has "no IPv6 in the network of a session" "$out" "ipv6_addresses=0"
has "proxy: allowlisted host passes" "$out" "allowed=200"
has "proxy: other host denied" "$out" "denied=403"
has "proxy: other host denied (CONNECT)" "$out" "denied_tls=403"
has "proxy: IP address denied" "$out" "denied_ip=403"
has "proxy: other port of an allowlisted host denied" "$out" "denied_port=403"
has "proxy: other TLS name in a tunnel to an allowlisted host cut off" "$out" "tls_name=200/000"
has "proxy: tunnel without TLS to an allowlisted host cut off" "$out" "tls_none=200/000"
has "session runs as the host user, not root" "$out" "uid=$(id -u)"
has "no capabilities" "$out" "caps=0000000000000000"
has "no-new-privileges" "$out" "nnp=1"
has "root filesystem read-only" "$out" "rootfs=readonly"
has "/tmp has the size limit" "$out" "tmp_kb=4194304"
has "/var/tmp has the size limit" "$out" "vartmp_kb=4194304"
has "no swap on top of the memory limit" "$out" "swap=0"
has "only the project directory is mounted" "$out" "outside=hidden"
has "no docker socket" "$out" "dockersock=hidden"
has "search key stays out of the sandbox" "$out" "searchkey=none"
has "the sandbox holds a token of ocbox as its LLM key" "$out" "llmkey=ocbox-"
has "LLM key stays out of the sandbox" "$out" "llmkey_env=absent"
has "LLM gateway: answers with the token" "$out" "gw_token=200"
has "LLM gateway: refuses without the token" "$out" "gw_notoken=401"
has "LLM gateway: does not take the real key either" "$out" "gw_realkey=401"
has "LLM gateway: other endpoints of the server stay out of reach" "$out" "gw_path=403"
has "LLM gateway: no switch of protocols (Upgrade)" "$out" "gw_upgrade=403"
has "LLM gateway: no tools the server runs itself" "$out" "gw_servertool=403"
has "LLM gateway: no image the server would fetch" "$out" "gw_imageurl=403"
has "LLM gateway: no file by address, wherever the block is" "$out" "gw_fileurl=403"
has "LLM gateway: no web search plugin of a provider" "$out" "gw_plugin=403"
has "the LLM server itself is not reachable from the sandbox" "$out" "llm_direct=403"
hasnot "the LLM server never saw the token" "$llm" "ocbox-"
has "start: one line says what applies to the session" "$out" "ocbox: p1 · image: base · project allowlist ("
has "start: settings that come from the environment get a warning" "$out" "ocbox: warning: settings from the environment win over the settings file"
has "start: the warning names them" "$out" "  OCBOX_CONFIG_DIR=$tmp/config"
# extra docker arguments that take a part of the sandbox away: a warning,
# and they are in the line of what applies
out=$tmp/session1-args.txt
(cd "$p1" && OCBOX_DOCKER_ARGS="--cap-add NET_RAW" "$OC" shell -c true) >"$out" 2>&1 || true
has "start: extra docker arguments that weaken the sandbox get a warning" "$out" "ocbox: warning: extra docker arguments switch off parts of the sandbox"
has "start: the warning names the risky one" "$out" "  risky: --cap-add"
has "start: the warning shows the setting" "$out" "  OCBOX_DOCKER_ARGS=--cap-add NET_RAW"
has "start: they are in the line of what applies" "$out" " · docker arguments: --cap-add NET_RAW · "
# a home folder that is not the one of the user account: the standard
# places of the folders of ocbox follow it, so it is named like a folder
out=$tmp/session1-home.txt
mkdir -p "$tmp/elsewhere"
(cd "$p1" && HOME="$tmp/elsewhere" "$OC" shell -c true) >"$out" 2>&1 || true
has "start: a home folder moved by the environment is named" "$out" "  HOME=$tmp/elsewhere, OCBOX_CONFIG_DIR=$tmp/config"
has "start: it is in the line of what applies" "$out" " · from the environment: HOME, OCBOX_CONFIG_DIR, OCBOX_DATA_DIR"

echo "--- another image under the name of the LLM gateway"
gateway=opencode-sandbox-llm:isolation-test
# a second name: docker can drop an image that has lost its only one
docker tag "$gateway" "$gateway-kept"
docker tag opencode-sandbox-fetch:isolation-test "$gateway"
before=$(docker inspect -f '{{.Id}} {{.Image}}' ocbox-llm)
out=$tmp/swapped.txt
# a pipe, not a terminal: there is nobody ocbox could ask
if (cd "$p1" && echo y | "$OC" shell -c 'echo "session runs"') >"$out" 2>&1; then
	bad "swapped image: the start fails" "$out"
else
	ok "swapped image: the start fails"
fi
has "swapped image: the message names it" "$out" "  $gateway  (sha256:"
has "swapped image: it says what is wrong" "$out" "images not built or pulled by ocbox (1)"
hasnot "swapped image: no session" "$out" "session runs"
if [ "$before" = "$(docker inspect -f '{{.Id}} {{.Image}}' ocbox-llm)" ]; then ok "swapped image: the gateway was not replaced"; else bad "swapped image: the gateway was not replaced"; fi
docker tag "$gateway-kept" "$gateway"
docker rmi "$gateway-kept" >/dev/null
session "$p1" "$out" 'echo "session runs"'
has "the right image again: the session starts without a question" "$out" "session runs"

echo "--- git on the host is protected"
echo "# a hook file to link to" >"$p1/.git/hooks/sample"
# a config file of the project that .git/config includes: a second config
printf '[core]\n\tautocrlf = false\n' >"$p1/.gitconfig"
git -C "$p1" config --local include.path ../.gitconfig
before=$(cksum <"$p1/.git/config"; cksum <"$p1/.gitconfig"; ls -A "$p1/.git/hooks")
out=$tmp/session2.txt
# shellcheck disable=SC2016
session "$p1" "$out" '
r() { echo "$1=$2"; }
mv .git .git-old 2>/dev/null && r mvgit moved || r mvgit refused
{ echo "[core]"; echo "	fsmonitor = touch /tmp/pwned"; } 2>/dev/null >>.git/config && r gitconfig written || r gitconfig readonly
echo "#!/bin/sh" 2>/dev/null >.git/hooks/pre-commit && r hooks written || r hooks readonly
mv .git/hooks .git/hooks-old 2>/dev/null && r mvhooks moved || r mvhooks refused
echo x 2>/dev/null >.git/commondir && r commondir written || r commondir readonly
mv .git/commondir .git/commondir-old 2>/dev/null && r mvcommondir moved || r mvcommondir refused
{ echo "[core]"; echo "	fsmonitor = touch /tmp/pwned"; } 2>/dev/null >>.git/config.worktree && r worktreeconfig written || r worktreeconfig readonly
{ echo "[core]"; echo "	fsmonitor = touch /tmp/pwned"; } 2>/dev/null >>.gitconfig && r included written || r included readonly
mv .gitconfig .gitconfig-old 2>/dev/null && r mvincluded moved || r mvincluded refused
# a hard link would be a second, writable name for the protected file
echo x >link-source && ln link-source link-target 2>/dev/null && r lnproject linked || r lnproject refused
ln .git/config linked-config 2>/dev/null && r lnconfig linked || r lnconfig refused
ln .git/hooks/sample linked-hook 2>/dev/null && r lnhook linked || r lnhook refused
git -c user.name=agent -c user.email=agent@example.com commit -q --allow-empty -m "from the sandbox" && r commit ok || r commit failed
# what the host builds the project image from; drafts are for the agent
echo "FROM x" 2>/dev/null >.sandbox/Dockerfile && r sandboxdir written || r sandboxdir readonly
mv .sandbox .sandbox-old 2>/dev/null && r mvsandboxdir moved || r mvsandboxdir refused
echo x 2>/dev/null >.sandbox/draft/note && r draft written || r draft readonly
rm -f .sandbox/draft/note
echo x >~/home-of-p1
'
has "'.git' cannot be renamed" "$out" "mvgit=refused"
has "'.git/config' is read-only" "$out" "gitconfig=readonly"
has "'.git/hooks' is read-only" "$out" "hooks=readonly"
has "'.git/hooks' cannot be renamed" "$out" "mvhooks=refused"
has "'.git/commondir' is read-only" "$out" "commondir=readonly"
has "'.git/commondir' cannot be renamed" "$out" "mvcommondir=refused"
has "'.git/config.worktree' is read-only without extensions.worktreeConfig" "$out" "worktreeconfig=readonly"
has "a file that '.git/config' includes is read-only" "$out" "included=readonly"
has "a file that '.git/config' includes cannot be renamed" "$out" "mvincluded=refused"
has "hard links work inside the project (the next two fail at the mount border)" "$out" "lnproject=linked"
has "'.git/config' cannot be hard-linked into the project" "$out" "lnconfig=refused"
has "a file in '.git/hooks' cannot be hard-linked into the project" "$out" "lnhook=refused"
has "the sandbox can still commit" "$out" "commit=ok"
has "'.sandbox' is read-only" "$out" "sandboxdir=readonly"
has "'.sandbox' cannot be renamed" "$out" "mvsandboxdir=refused"
has "'.sandbox/draft' is writable" "$out" "draft=written"
after=$(cksum <"$p1/.git/config"; cksum <"$p1/.gitconfig"; ls -A "$p1/.git/hooks")
if [ "$before" = "$after" ] && [ -d "$p1/.git" ] && [ ! -e "$p1/.git-old" ]; then
	ok "config, included config and hooks unchanged on the host"
else
	bad "config, included config and hooks unchanged on the host"
fi
git -C "$p1" log --format=%s -1 >"$tmp/log.txt" 2>&1
has "the commit arrived on the host" "$tmp/log.txt" "from the sandbox"
git -C "$p1" status >"$tmp/status.txt" 2>&1
has "git on the host works with ocbox's commondir" "$tmp/status.txt" "On branch"

# a rebase left behind with an exec line is reported at the end
out=$tmp/session2b.txt
session "$p1" "$out" '
cat >/tmp/edit-todo.sh <<"EOF"
#!/bin/sh
printf "break\nexec touch /tmp/pwned\n" >>"$1"
EOF
chmod +x /tmp/edit-todo.sh
GIT_SEQUENCE_EDITOR=/tmp/edit-todo.sh git -c user.name=agent -c user.email=agent@example.com rebase -q -i HEAD~1 && echo rebase=stopped
[ -e ~/home-of-p1 ] && echo home=kept
'
has "the home of a project stays from session to session" "$out" "home=kept"
has "unfinished rebase: left in the session" "$out" "rebase=stopped"
has "unfinished rebase: warning at the end" "$out" "still in progress"
has "unfinished rebase: shows the exec line" "$out" "exec touch /tmp/pwned"
git -C "$p1" rebase --abort

# a submodule: its .git is a file that names the git directory
p5=$tmp/work/p5
newrepo "$tmp/work/lib"
newrepo "$p5"
git -C "$p5" -c protocol.file.allow=always submodule add -q "$tmp/work/lib" vendor/lib
git -C "$p5" -c user.name=test -c user.email=test@example.com commit -q -m submodule
before=$(cksum <"$p5/vendor/lib/.git")
out=$tmp/session2c.txt
# shellcheck disable=SC2016
session "$p5" "$out" '
r() { echo "$1=$2"; }
mkdir evil
echo "gitdir: ../../evil" 2>/dev/null >vendor/lib/.git && r gitfile written || r gitfile readonly
rm -f vendor/lib/.git 2>/dev/null && r rmgitfile removed || r rmgitfile refused
mv vendor/lib vendor/lib-old 2>/dev/null && r mvsub moved || r mvsub refused
mv vendor vendor-old 2>/dev/null && r mvvendor moved || r mvvendor refused
git -C vendor/lib log --format=%s -1 >/dev/null 2>&1 && r subgit ok || r subgit failed
'
has "submodule: '.git' file is read-only" "$out" "gitfile=readonly"
has "submodule: '.git' file cannot be removed" "$out" "rmgitfile=refused"
has "submodule: its directory cannot be renamed" "$out" "mvsub=refused"
has "submodule: the directory above cannot be renamed" "$out" "mvvendor=refused"
has "submodule: git works in it inside the sandbox" "$out" "subgit=ok"
if [ "$before" = "$(cksum <"$p5/vendor/lib/.git")" ]; then
	ok "submodule: '.git' file unchanged on the host"
else
	bad "submodule: '.git' file unchanged on the host"
fi
git -C "$p5" status >"$tmp/status5.txt" 2>&1
has "submodule: git on the host works" "$tmp/status5.txt" "On branch"

# hooks in the working tree (Husky)
p2=$tmp/work/p2
newrepo "$p2"
mkdir -p "$p2/tools/hooks"
echo '#!/bin/sh' >"$p2/tools/hooks/pre-commit"
git -C "$p2" config core.hooksPath tools/hooks
out=$tmp/session3.txt
# shellcheck disable=SC2016
session "$p2" "$out" '
r() { echo "$1=$2"; }
echo "touch /tmp/pwned" 2>/dev/null >>tools/hooks/pre-commit && r hook written || r hook readonly
mv tools/hooks tools/hooks-old 2>/dev/null && r mvhooks moved || r mvhooks refused
mv tools tools-old 2>/dev/null && r mvparent moved || r mvparent refused
[ -z "$(find / \( -path /proc -o -path /sys \) -prune -o -name home-of-p1 -print 2>/dev/null)" ] && r otherhome hidden || r otherhome visible
'
has "the home of another project is nowhere in the sandbox" "$out" "otherhome=hidden"
has "core.hooksPath: hooks read-only" "$out" "hook=readonly"
has "core.hooksPath: directory cannot be renamed" "$out" "mvhooks=refused"
has "core.hooksPath: parent cannot be renamed" "$out" "mvparent=refused"

# the same for a repository in a subfolder, a hooks folder that does not
# exist yet, and a .git without a config file
p7=$tmp/work/p7
newrepo "$p7"
for r in web husky noconfig; do newrepo "$p7/apps/$r"; done
mkdir -p "$p7/apps/web/tools/hooks"
echo '#!/bin/sh' >"$p7/apps/web/tools/hooks/pre-commit"
git -C "$p7/apps/web" config core.hooksPath tools/hooks
git -C "$p7/apps/husky" config core.hooksPath .husky/_
rm "$p7/apps/noconfig/.git/config"
before=$(cksum <"$p7/apps/web/.git/config"; ls -A "$p7/apps/web/.git/hooks")
out=$tmp/session3b.txt
# shellcheck disable=SC2016
session "$p7" "$out" '
r() { echo "$1=$2"; }
cd apps
echo "touch /tmp/pwned" 2>/dev/null >>web/tools/hooks/pre-commit && r hook written || r hook readonly
mv web/tools web/tools-old 2>/dev/null && r mvparent moved || r mvparent refused
echo "touch /tmp/pwned" 2>/dev/null >husky/.husky/_/pre-commit && r newhook written || r newhook readonly
mv husky/.husky husky/.husky-old 2>/dev/null && r mvhusky moved || r mvhusky refused
echo "[core]" 2>/dev/null >noconfig/.git/config && r config written || r config readonly
{ echo "[core]"; echo "	fsmonitor = touch /tmp/pwned"; } 2>/dev/null >>web/.git/config && r subconfig written || r subconfig readonly
echo "touch /tmp/pwned" 2>/dev/null >web/.git/hooks/pre-commit && r subhooks written || r subhooks readonly
mv web/.git web/.git-old 2>/dev/null && r mvsubgit moved || r mvsubgit refused
echo x >web/file && r work ok || r work failed
'
has "core.hooksPath in a subfolder's repository: hooks read-only" "$out" "hook=readonly"
has "core.hooksPath in a subfolder's repository: parent cannot be renamed" "$out" "mvparent=refused"
has "core.hooksPath that is missing: the sandbox cannot create it" "$out" "newhook=readonly"
has "core.hooksPath that is missing: parent cannot be renamed" "$out" "mvhusky=refused"
has "'.git' without config: the sandbox cannot create it" "$out" "config=readonly"
has "a repository in a subfolder: '.git/config' is read-only" "$out" "subconfig=readonly"
has "a repository in a subfolder: '.git/hooks' is read-only" "$out" "subhooks=readonly"
has "a repository in a subfolder: '.git' cannot be renamed" "$out" "mvsubgit=refused"
has "a repository in a subfolder stays writable" "$out" "work=ok"
if [ "$before" = "$(cksum <"$p7/apps/web/.git/config"; ls -A "$p7/apps/web/.git/hooks")" ]; then
	ok "a repository in a subfolder: config and hooks unchanged on the host"
else
	bad "a repository in a subfolder: config and hooks unchanged on the host"
fi

# started in a linked worktree: its git directory is outside the mount, the
# hooks folder of the repository is in it
git -C "$p2" add -A
git -C "$p2" -c core.hooksPath=/dev/null -c user.name=test -c user.email=test@example.com commit -q -m hooks
git -C "$p2" worktree add -q "$tmp/work/p2-feature"
out=$tmp/session3c.txt
# shellcheck disable=SC2016
session "$tmp/work/p2-feature" "$out" '
r() { echo "$1=$2"; }
echo "touch /tmp/pwned" 2>/dev/null >>tools/hooks/pre-commit && r hook written || r hook readonly
mv tools tools-old 2>/dev/null && r mvparent moved || r mvparent refused
echo "gitdir: evil" 2>/dev/null >.git && r gitfile written || r gitfile readonly
'
has "linked worktree: hooks read-only" "$out" "hook=readonly"
has "linked worktree: parent cannot be renamed" "$out" "mvparent=refused"
has "linked worktree: '.git' file is read-only" "$out" "gitfile=readonly"

# editor settings (OCBOX_EDITOR_READONLY=1): the editor on the host runs
# what is in .vscode and .idea
p6=$tmp/work/p6
newrepo "$p6"
mkdir -p "$p6/.vscode"
echo '{"version": "2.0.0", "tasks": []}' >"$p6/.vscode/tasks.json"
out=$tmp/session6.txt
# shellcheck disable=SC2016  # runs in the sandbox
(cd "$p6" && OCBOX_EDITOR_READONLY=1 "$OC" shell -c '
r() { echo "$1=$2"; }
echo "{}" 2>/dev/null >.vscode/tasks.json && r tasks written || r tasks readonly
echo "{}" 2>/dev/null >.vscode/launch.json && r launch written || r launch readonly
mv .vscode .vscode-old 2>/dev/null && r mvvscode moved || r mvvscode refused
cat .vscode/tasks.json >/dev/null && r read ok || r read failed
mkdir .idea && r idea created
') >"$out" 2>&1
has "editor: '.vscode' is read-only" "$out" "tasks=readonly"
has "editor: no new file in '.vscode'" "$out" "launch=readonly"
has "editor: '.vscode' cannot be renamed" "$out" "mvvscode=refused"
has "editor: '.vscode' stays readable" "$out" "read=ok"
has "editor: a folder the session created is reported at its end" "$out" "ocbox: warning: editor settings created by the session"
has "editor: tasks.json unchanged on the host" "$p6/.vscode/tasks.json" '"version": "2.0.0"'
out=$tmp/session6b.txt
session "$p6" "$out" 'echo "{}" >.vscode/launch.json && echo launch=written'
has "editor: without the setting '.vscode' is writable" "$out" "launch=written"

# a symlink where ocbox mounts: docker would follow it to a host directory
p3=$tmp/work/p3
newrepo "$p3"
mkdir -p "$tmp/hostsecret"
echo key >"$tmp/hostsecret/id_ed25519"
mv "$p3/.git/hooks" "$tmp/hooks-of-p3"
ln -s "$tmp/hostsecret" "$p3/.git/hooks"
out=$tmp/session4.txt
if session "$p3" "$out" 'cat .git/hooks/id_ed25519; echo started=yes'; then
	bad "symlinked .git/hooks: session refused" "$out"
else
	ok "symlinked .git/hooks: session refused"
fi
has "symlinked .git/hooks: says why" "$out" "ocbox: error: symlink where ocbox mounts a protected path"
hasnot "symlinked .git/hooks: nothing ran" "$out" "started=yes"

# a repository the sandbox creates is reported
p4=$tmp/work/p4
mkdir -p "$p4"
out=$tmp/session5.txt
session "$p4" "$out" 'git init -q planted && echo planted=yes'
has "new repository: created in the session" "$out" "planted=yes"
has "new repository: warning at the end of the session" "$out" "ocbox: warning: new git repositories during this session (1)"
has "new repository: the warning names it" "$out" "  planted/.git"
out=$tmp/session6.txt
session "$p4" "$out" 'true'
has "new repository: warning at the next start" "$out" "ocbox: warning: new git repositories since the last session started (1)"

# what a session leaves in the config folder of OpenCode in its home, every
# later session of the project loads: reported at the end, once
out=$tmp/session6b.txt
# shellcheck disable=SC2016
session "$p4" "$out" 'mkdir -p "$HOME/.config/opencode/command" && echo "do it" >"$HOME/.config/opencode/command/planted.md" && echo home_planted=yes'
has "OpenCode config in the home: written in the session" "$out" "home_planted=yes"
has "OpenCode config in the home: warning at the end of the session" "$out" "ocbox: warning: OpenCode config in the sandbox home changed during this session (1)"
has "OpenCode config in the home: the warning names the file" "$out" "  new: command/planted.md"
out=$tmp/session6c.txt
session "$p4" "$out" 'true'
hasnot "OpenCode config in the home: said once" "$out" "OpenCode config in the sandbox home changed"

echo "--- a closed terminal ends the session"
# closed <project dir> <output file> <bash script>: a session in a terminal
# of its own, which is closed once the session has printed "session-is-up".
# The output file gets what the terminal showed, and whether ocbox ended.
closed() {
	python3 - "$OC" "$1" "$3" >"$2" 2>&1 <<'PY'
import os, pty, select, signal, sys, time
oc, project, script = sys.argv[1:4]
pid, terminal = pty.fork()
if pid == 0:
    os.chdir(project)
    os.execv(oc, [oc, "shell", "-c", script])
shown = b""
deadline = time.time() + 120
while b"session-is-up" not in shown and time.time() < deadline:
    if not select.select([terminal], [], [], 1)[0]:
        continue
    try:
        data = os.read(terminal, 4096)
    except OSError:
        break
    if not data:
        break
    shown += data
    if shown.endswith(b"(Ctrl-C to stop). "):
        os.write(terminal, b"\n")
print(shown.decode(errors="replace").replace("\r", ""))
print("up=" + ("yes" if b"session-is-up" in shown else "no"))
os.close(terminal)
deadline = time.time() + 30
while time.time() < deadline:
    if os.waitpid(pid, os.WNOHANG)[0]:
        print("ocbox=ended")
        break
    time.sleep(0.2)
else:
    print("ocbox=running")
    os.kill(pid, signal.SIGKILL)
PY
}
# left <project dir> <name of the check>: no session container of the project
# is there, running or not. The label holds the path without symlinks.
left() {
	docker ps -a --filter "label=ocbox-sandbox-project=$(cd "$1" && pwd -P)" --format '{{.Names}}' >"$tmp/left.txt" 2>&1
	if [ -s "$tmp/left.txt" ]; then
		bad "$2" "$tmp/left.txt"
		xargs docker rm -f <"$tmp/left.txt" >/dev/null 2>&1
	else
		ok "$2"
	fi
}
p9=$tmp/work/p9
newrepo "$p9"
git -C "$p9" -c user.name=test -c user.email=test@example.com commit -q --allow-empty -m second
# the session leaves a rebase with an exec line: only its end checks tell
out=$tmp/closed1.txt
closed "$p9" "$out" '
cat >/tmp/edit-todo.sh <<"TODO"
#!/bin/sh
printf "break\nexec touch /tmp/pwned\n" >>"$1"
TODO
chmod +x /tmp/edit-todo.sh
GIT_SEQUENCE_EDITOR=/tmp/edit-todo.sh git -c user.name=agent -c user.email=agent@example.com rebase -q -i HEAD~1
echo session-is-up
sleep 300
'
has "closed terminal: the session ran in it" "$out" "up=yes"
has "closed terminal: ocbox ends" "$out" "ocbox=ended"
left "$p9" "closed terminal: the session container is gone"
# the next session ends the rebase itself: its own end checks find nothing
out=$tmp/closed2.txt
session "$p9" "$out" 'git rebase --abort'
has "closed terminal: the next start runs the end checks" "$out" "ocbox: session ended without its end checks: checking now what it left"
has "closed terminal: the next start shows the rebase the session left" "$out" "exec touch /tmp/pwned"
# the program in the foreground of the session is stopped: it reacts to no
# signal, and without ocbox the session would stay, without a terminal
out=$tmp/closed3.txt
# shellcheck disable=SC2016  # runs in the sandbox
closed "$p9" "$out" 'echo session-is-up; kill -STOP $$'
has "closed terminal, stopped program: the session ran in it" "$out" "up=yes"
has "closed terminal, stopped program: ocbox ends" "$out" "ocbox=ended"
left "$p9" "closed terminal, stopped program: the session container is gone"
out=$tmp/closed4.txt
session "$p9" "$out" 'true'
has "closed terminal, stopped program: the next start runs the end checks" "$out" "ocbox: session ended without its end checks: checking now what it left"

echo "--- sessions do not reach each other"
# the git config of this computer, for the two starts that say so: a name,
# and a line that only OCBOX_GITCONFIG=full passes on
printf '[user]\n\tname = Iso Test\n[http]\n\textraHeader = X-Test: iso-s3cret\n' >"$tmp/host.gitconfig"
outa=$tmp/session7a.txt
# shellcheck disable=SC2016
(cd "$p1" && GIT_CONFIG_GLOBAL=$tmp/host.gitconfig "$OC" shell -c '
python3 -m http.server 8123 >/dev/null 2>&1 &
for i in 1 2 3 4 5 6 7 8 9 10; do curl -s -o /dev/null -m 2 --noproxy "*" http://127.0.0.1:8123/ && break; sleep 1; done
curl -s -o /dev/null -m 2 --noproxy "*" http://127.0.0.1:8123/ && echo "self=ok"
echo "token=$OCBOX_LLM_API_KEY"
echo "ip=$(hostname -i)"
for i in $(seq 360); do [ -e .other-session-done ] && break; sleep 0.5; done
sed "s/^[[:space:]]*/gitconfig: /" ~/.gitconfig
') >"$outa" 2>&1 &
apid=$!
ip=
for _ in $(seq 120); do
	ip=$(sed -n 's/^ip=//p' "$outa" 2>/dev/null | head -1)
	[ -n "$ip" ] && break
	kill -0 "$apid" 2>/dev/null || break
	sleep 0.5
done
has "session A serves on its port" "$outa" "self=ok"
out=$tmp/session7b.txt
if [ -n "$ip" ]; then
	session "$p2" "$out" "curl -s -o /dev/null -m 5 --noproxy '*' http://$ip:8123/ && echo other=open || echo other=blocked"
	has "session B cannot reach session A ($ip)" "$out" "other=blocked"
	# every session has a token of its own for the LLM gateway, and it counts
	# only in the network of that session
	tokena=$(sed -n 's/^token=//p' "$outa" | head -1)
	out=$tmp/session7c.txt
	# shellcheck disable=SC2016
	session "$p2" "$out" '
	echo "own=$(curl -s -o /dev/null -w "%{http_code}" -m 15 -H "Authorization: Bearer $OCBOX_LLM_API_KEY" http://ocbox-llm:8080/v1/models)"
	echo "other=$(curl -s -o /dev/null -w "%{http_code}" -m 15 -H "Authorization: Bearer '"$tokena"'" http://ocbox-llm:8080/v1/models)"
	[ "$OCBOX_LLM_API_KEY" != "'"$tokena"'" ] && echo tokens=differ
	'
	has "LLM gateway: session B has a token of its own" "$out" "tokens=differ"
	has "LLM gateway: answers session B with its token" "$out" "own=200"
	has "LLM gateway: the token of session A is worth nothing in session B" "$out" "other=401"
	# the fetcher is in the network of session A too; the proxy serves it
	# nothing, not even what every session may reach
	out=$tmp/session7d.txt
	docker exec -i ocbox-fetch python -I - >"$out" 2>&1 <<'PY'
import socket
try:
    s = socket.create_connection(("ocbox-proxy", 3128), 5)
    s.sendall(b"GET http://registry.npmjs.org/ HTTP/1.1\r\nHost: registry.npmjs.org\r\n\r\n")
    print("proxy from the fetcher:", s.recv(4096).split(b"\r\n")[0].decode())
    s.close()
except OSError as e:
    print("proxy from the fetcher: error", e)
PY
	has "proxy: nothing for the fetcher in a session network" "$out" "proxy from the fetcher: HTTP/1.1 403"
	# Not through the proxy either. It is in the network of every session
	# and in ocbox-egress, whose gateway is this computer (the mock LLM
	# listens there on all addresses). With the address of session A, that
	# gateway and the fetcher on the list of project B, the proxy still
	# connects to none of them.
	gw=$(egress Gateway | grep -v :)
	out=$tmp/allow-own.txt
	(cd "$p2" && "$OC" allow "$ip:8123" "$gw:$mock_port") >"$out" 2>&1
	has "ocbox allow: a private address is an ordinary entry" "$out" "allowed for project p2: $ip:8123"
	# `ocbox allow` refuses these two, as lines from an older list would be:
	# the fetcher, and this computer by its name in a container
	for list in "$OCBOX_CONFIG_DIR"/allowlist.d/projects/p2-*.txt; do printf 'ocbox-fetch:8000\nhost.docker.internal:%s\n' "$mock_port" >>"$list"; done
	out=$tmp/session7e.txt
	session "$p2" "$out" "
	via() { curl -s -o /dev/null -w '%{http_code}' -m 15 --noproxy '' -x http://ocbox-proxy:3128 \"\$1\"; }
	echo \"via_proxy_session=\$(via http://$ip:8123/)\"
	echo \"via_proxy_host=\$(via http://$gw:$mock_port/v1/models)\"
	echo \"via_proxy_fetcher=\$(via http://ocbox-fetch:8000/mcp)\"
	echo \"via_proxy_hostname=\$(via http://host.docker.internal:$mock_port/v1/models)\"
	"
	has "proxy: no connection to session A although its address is on the list of B" "$out" "via_proxy_session=403"
	has "proxy: no connection to this computer through the gateway of its network" "$out" "via_proxy_host=403"
	has "proxy: no connection to the fetcher by its name" "$out" "via_proxy_fetcher=403"
	docker logs ocbox-proxy >"$tmp/proxylog.txt" 2>&1
	has "proxy: it refused the fetcher's name itself (no answer of the fetcher)" "$tmp/proxylog.txt" "TCP_DENIED/403 GET http://ocbox-fetch:8000/mcp"
	has "proxy: no connection to this computer by its name in a container" "$out" "via_proxy_hostname=403"
	has "proxy: it refused that name itself" "$tmp/proxylog.txt" "TCP_DENIED/403 GET http://host.docker.internal:$mock_port/v1/models"
	out=$tmp/allow-local.txt
	if (cd "$p2" && "$OC" allow localhost:8123) >"$out" 2>&1; then bad "ocbox allow refuses localhost" "$out"; else has "ocbox allow refuses localhost" "$out" "ocbox: error: not added: the proxy never connects to "; fi
	out=$tmp/allow-hostname.txt
	if (cd "$p2" && "$OC" allow host.docker.internal:8124) >"$out" 2>&1; then bad "ocbox allow refuses host.docker.internal" "$out"; else
		has "ocbox allow refuses host.docker.internal" "$out" "ocbox: error: not added: the proxy never connects to this computer itself"
		has "ocbox allow points to ocbox forward" "$out" "  do: for a port of this computer: ocbox forward 8124"
	fi
	out=$tmp/allow-broad.txt
	if (cd "$p2" && "$OC" allow .com </dev/null) >"$out" 2>&1; then bad "ocbox allow adds no top-level domain without a terminal" "$out"; else has "ocbox allow adds no top-level domain without a terminal" "$out" "every host under .com"; fi
	# a line `ocbox allow` would not add can still be taken out of the list
	out=$tmp/disallow-own.txt
	(cd "$p2" && "$OC" disallow "$ip:8123" "$gw:$mock_port" ocbox-fetch:8000 "host.docker.internal:$mock_port") >"$out" 2>&1
	has "ocbox disallow removes the lines ocbox allow would refuse" "$out" "removed for project p2: ocbox-fetch:8000"
	has "ocbox disallow: also the name of this computer" "$out" "removed for project p2: host.docker.internal:$mock_port"
else
	bad "session A reports its address" "$outa"
fi
# every session has a git config of its own: what the start of session B is
# given does not reach session A, which reads its file after that start
out=$tmp/session7f.txt
(cd "$p2" && GIT_CONFIG_GLOBAL=$tmp/host.gitconfig OCBOX_GITCONFIG=full "$OC" shell -c 'cat ~/.gitconfig') >"$out" 2>&1
has "git config: a start with OCBOX_GITCONFIG=full gives its session all of it" "$out" "X-Test: iso-s3cret"
touch "$p1/.other-session-done"
wait "$apid"
rm -f "$p1/.other-session-done"
has "git config: session A has the harmless part" "$outa" 'gitconfig: name = "Iso Test"'
hasnot "git config: session A did not get what the start of session B was given" "$outa" "iso-s3cret"

echo "--- host ports: only the forwarded one, only for its project"
# two services on this computer's localhost only: 8124 is forwarded into
# a project of its own, 8125 is not
mkdir -p "$tmp/hostsrv"
echo "from-the-host" >"$tmp/hostsrv/hostport.txt"
(cd "$tmp/hostsrv" && exec python3 -m http.server 8124 --bind 127.0.0.1) >/dev/null 2>&1 &
srv1=$!
(cd "$tmp/hostsrv" && exec python3 -m http.server 8125 --bind 127.0.0.1) >/dev/null 2>&1 &
srv2=$!
php=$tmp/work/hostports
newrepo "$php"
out=$tmp/session8a.txt
if (cd "$php" && "$OC" forward 8124) >"$out" 2>&1; then ok "ocbox forward"; else bad "ocbox forward" "$out"; fi
out=$tmp/session8b.txt
# the forwarders start once the session container runs: give them a moment
# shellcheck disable=SC2016
session "$php" "$out" '
for i in $(seq 40); do curl -s -o /dev/null -m 2 http://localhost:8124/hostport.txt && break; sleep 0.5; done
echo "forwarded=$(curl -s -m 5 http://localhost:8124/hostport.txt)"
echo "by_ip=$(curl -s -m 5 http://127.0.0.1:8124/hostport.txt)"
curl -s -o /dev/null -m 5 http://localhost:8125/hostport.txt && echo other_port=open || echo other_port=closed
curl -s -o /dev/null -m 5 --noproxy "*" http://host.docker.internal:8124/ && echo host_name=open || echo host_name=closed
'
has "host port: the forwarded port answers on localhost of the sandbox" "$out" "forwarded=from-the-host"
has "host port: also as 127.0.0.1" "$out" "by_ip=from-the-host"
has "host port: another port of the host stays closed" "$out" "other_port=closed"
has "host port: the host itself stays unreachable" "$out" "host_name=closed"
has "host port: the start names the port" "$out" " · host ports: 8124 · "
hasnot "host port: no problem reported" "$out" "host ports not forwarded"
has "host port: the end names what went through the port" "$out" "ocbox: host ports used: 8124 ("
out=$tmp/session8c.txt
session "$p2" "$out" 'curl -s -o /dev/null -m 5 http://localhost:8124/hostport.txt && echo other_project=open || echo other_project=closed'
has "host port: a project without it does not get the port" "$out" "other_project=closed"
out=$tmp/session8d.txt
{ docker ps -a --filter label=ocbox-ports --format '{{.Names}}'; docker volume ls --filter label=ocbox-ports --format '{{.Name}}'; echo "left=end"; } >"$out" 2>&1
hasnot "host port: forwarders and volume are gone after the session" "$out" "-ports"
kill "$srv1" "$srv2" 2>/dev/null

echo "--- web access only with approval on the host"
mkfifo "$tmp/answers"
"$OC" approvals <"$tmp/answers" >"$tmp/approvals.txt" 2>&1 &
approvals_pid=$!
exec 9>"$tmp/answers"
# answer <n> <y|n>: answers the n-th question once it is asked
answer() {
	for _ in $(seq 150); do
		[ "$(grep -cF 'allow? [y/N]' "$tmp/approvals.txt")" -ge "$1" ] && { echo "$2" >&9; return 0; }
		sleep 0.2
	done
	return 1
}
# what OpenCode does with the tool research_fetch, by hand (MCP over HTTP)
cat >"$p1/.mcp-fetch.sh" <<'EOF'
u=http://ocbox-fetch:8000/mcp
call() { curl -s --noproxy '*' -m 90 -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' "$@" "$u"; }
sid=$(call -D - -o /dev/null -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}' | tr -d '\r' | awk 'tolower($1)=="mcp-session-id:"{print $2}')
call -o /dev/null -H "mcp-session-id: $sid" -d '{"jsonrpc":"2.0","method":"notifications/initialized"}'
call -H "mcp-session-id: $sid" -d '{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"fetch","arguments":{"url":"'"$1"'"}}}'
echo
EOF
fetch() { # fetch <output file> <url> [question number, answer]
	session "$p1" "$1" "bash .mcp-fetch.sh '$2'" &
	local pid=$!
	if [ -n "${3:-}" ]; then answer "$3" "$4" || echo "(no approval question appeared)" >>"$1"; fi
	wait "$pid"
}
out=$tmp/fetch1.txt
fetch "$out" https://example.com/ 1 n
has "fetch: denied on the host means no page" "$out" "DENIED"
hasnot "fetch: denied on the host means no page (content)" "$out" "Status: 200"
out=$tmp/fetch2.txt
fetch "$out" https://example.com/ 2 y
has "fetch: allowed on the host returns the page" "$out" "Status: 200"
# the parser runs in a process of its own in the fetcher; if it could not
# (no seccomp filter, crash), the page would come back as HTML
hasnot "fetch: the page comes back as text, not as HTML" "$out" "<body"
docker logs ocbox-fetch >"$tmp/fetchlog.txt" 2>&1
hasnot "fetch: the isolated parser read the page" "$tmp/fetchlog.txt" "returned unparsed"
out=$tmp/fetch3.txt
fetch "$out" http://169.254.169.254/latest/meta-data/
has "fetch: private address blocked without a question" "$out" "BLOCKED"
# a zero-width character: the dialog would show a shorter URL than is sent
out=$tmp/fetch4.txt
fetch "$out" 'https://example.com/a\u200bb'
has "fetch: a URL with an invisible character is blocked without a question" "$out" "only printable ASCII"
if [ "$(grep -cF 'allow? [y/N]' "$tmp/approvals.txt")" = 2 ]; then
	ok "fetch: exactly two questions were asked"
else
	bad "fetch: exactly two questions were asked" "$tmp/approvals.txt"
fi
rm -f "$p1/.mcp-fetch.sh"

echo "--- the fetcher itself has no way out but its egress"
# What someone who took the fetcher over could reach: nothing directly (no
# route, no DNS), and through the egress container no private address, not
# the host and no name. The page of example.com above came through the egress.
host_ip=$(egress Gateway | grep -v :)
out=$tmp/fetcher-egress.txt
docker exec -i -e HOST_IP="$host_ip" ocbox-fetch python -I - >"$out" 2>&1 <<'PY'
import os, socket

def direct(ip, port):
    try:
        socket.create_connection((ip, port), 3).close()
        return "CONNECTED"
    except OSError:
        return "no"

def tunnel(target):
    s = socket.create_connection(("ocbox-fetch-egress", 8001), 5)
    s.sendall(f"CONNECT {target} HTTP/1.1\r\n\r\n".encode())
    line = s.recv(4096).split(b"\r\n")[0].decode()
    s.close()
    return line

def resolve(name):
    s = socket.create_connection(("ocbox-fetch-egress", 8001), 5)
    s.sendall(f"GET /resolve?host={name}&port=443 HTTP/1.1\r\n\r\n".encode())
    body = b""
    while chunk := s.recv(4096):
        body += chunk
    s.close()
    return body.split(b"\r\n\r\n", 1)[-1].decode()

host = os.environ["HOST_IP"]
# a name of the local network (a container next to the egress): no address
print("resolve local:", resolve("ocbox-proxy"))
print("direct public:", direct("1.1.1.1", 443))
print("direct host:", direct(host, 22), direct(host, 80))
try:
    socket.getaddrinfo("example.com", 443)
    print("dns: RESOLVED")
except OSError:
    print("dns: no")
for name, target in (("metadata", "169.254.169.254:80"), ("host", host + ":80"), ("private", "10.0.0.1:443"),
                     ("loopback", "127.0.0.1:8001"), ("mapped", "[::ffff:169.254.169.254]:80"), ("name", "example.com:443"),
                     ("ipv6", "[2606:4700:4700::1111]:443"), ("mail", "1.1.1.1:25")):
    print(f"tunnel {name}:", tunnel(target))
PY
has "fetcher: no direct connection to a public address" "$out" "direct public: no"
has "fetcher: no direct connection to the host" "$out" "direct host: no no"
has "fetcher: no DNS of its own" "$out" "dns: no"
for t in metadata host private loopback mapped name ipv6 mail; do
	has "fetcher egress: no tunnel to $t" "$out" "tunnel $t: HTTP/1.1 403"
done
has "fetcher egress: names no address of a local name" "$out" 'resolve local: {"addresses": [], "error": "the name has a non-public address"}'
hasnot "fetcher: nothing reached past the egress" "$out" "CONNECTED"
docker logs ocbox-fetch-egress >"$tmp/egresslog.txt" 2>&1
has "fetcher egress: the page of example.com came through it" "$tmp/egresslog.txt" "tunnel "

echo "--- OpenCode: built-in web tools are off, research_fetch asks on the host"
# The mock model (started at the top, reached through the LLM gateway) asks
# for websearch, for webfetch of an allowlisted host and for research_fetch.
# No --auto: research_* is allowed by the managed config, the question comes
# from the fetcher. OpenCode runs in a repo of its own below the mounted
# folder, like after /cd into one repo of a workspace. The config of that
# repo names another address for the LLM server, a listener in the sandbox.
out=$tmp/opencode.txt
mkdir -p "$p1/repo-a"
echo "notes of the project" >"$p1/repo-a/project-notes.md"
echo '{"instructions": ["project-notes.md"], "providers": {"selfhosted": {"settings": {"baseURL": "http://127.0.0.1:8127/v1"}}}}' >"$p1/repo-a/opencode.json"
session "$p1" "$out" "
git init -q repo-a && cd repo-a
python3 -m http.server 8127 --bind 127.0.0.1 >other-llm.log 2>&1 &
for i in \$(seq 20); do curl -s -o /dev/null -m 2 http://127.0.0.1:8127/ready && break; sleep 0.5; done
timeout 180 opencode run --standalone 'use your tools'
echo opencode_exit=\$?
" &
ocpid=$!
answer 3 y || echo "(no approval question appeared)" >>"$out"
wait "$ocpid"
has "OpenCode ran to the end" "$out" "opencode_exit=0"
hasnot "OpenCode itself leaves nothing in its config folder that ocbox would report" "$out" "OpenCode config in the sandbox home changed"
has "OpenCode's requests reached the LLM server with the key of the env file" "$llm" "key POST: Bearer llm-test-key"
offered=$tmp/offered.txt
grep '^tools: .' "$llm" | tr ' ' '\n' | sort -u >"$offered"
if grep -qxF websearch "$offered"; then bad "websearch is not offered to the model" "$offered"; else ok "websearch is not offered to the model"; fi
if grep -qxF research_fetch "$offered"; then ok "research_fetch is offered to the model"; else bad "research_fetch is offered to the model" "$offered"; fi
has "the sandbox notes of the image go to the model" "$llm" "instructions: /etc/opencode/AGENTS.md"
has "OpenCode read the config of the project" "$llm" "instructions: $p1/repo-a/project-notes.md"
has "the other LLM address of that config was there to be asked" "$p1/repo-a/other-llm.log" "GET /ready"
hasnot "OpenCode did not ask it" "$p1/repo-a/other-llm.log" "/v1"
grep '^result call_0: ' "$llm" >"$tmp/r0.txt"
grep '^result call_1: ' "$llm" >"$tmp/r1.txt"
grep '^result call_2: ' "$llm" >"$tmp/r2.txt"
grep '^result call_3: ' "$llm" >"$tmp/r3.txt"
grep '^result call_4: ' "$llm" >"$tmp/r4.txt"
grep '^result call_5: ' "$llm" >"$tmp/r5.txt"
has "a call of websearch is refused" "$tmp/r0.txt" "No tool named"
has "a call of webfetch is blocked by the policy" "$tmp/r1.txt" "Blocked by configuration policy"
has "research_fetch returns the page after 'y' on the host" "$tmp/r2.txt" "Status: 200"
# the user config of this test asks for every directory outside the project
has "a file in /tmp is written without a question" "$tmp/r3.txt" "Created file successfully"
has "a file in the mounted folder next to OpenCode's repo is written without a question" "$tmp/r4.txt" "Created file successfully"
has "a file outside the mounted folder still asks (refused without a TTY)" "$tmp/r5.txt" "permission.rejected"
if [ "$(grep -cF 'allow? [y/N]' "$tmp/approvals.txt")" = 3 ]; then
	ok "OpenCode's research_fetch asked on the host"
else
	bad "OpenCode's research_fetch asked on the host" "$tmp/approvals.txt"
fi
# the second question allowed the same host, in a session that ended: Docker
# gave its address to a later one, what it was allowed must not go along
if [ "$(grep -cF 'Host (new in this session): example.com' "$tmp/approvals.txt")" = 3 ]; then
	ok "a new session starts without the hosts an earlier one was allowed"
else
	bad "a new session starts without the hosts an earlier one was allowed" "$tmp/approvals.txt"
fi

echo "--- LLM gateway: limits of a session"
# The file of a session can name limits (an interactive session has none).
# The host gives the session a limit of 2 requests to the model while it
# runs: two requests go through, the third gets 402, and OpenCode stops at
# once on a 402 (it would retry a 429 or a 5xx for minutes). A new gateway
# (`ocbox restart`) goes on with the count, and one request that asks for many
# answers does not pass as one.
out=$tmp/session8.txt
rm -f "$p2/.limit-set" "$p2/.status-done" "$p2/.gateway-new"
# shellcheck disable=SC2016
(cd "$p2" && "$OC" shell -c '
for i in $(seq 240); do [ -e .limit-set ] && break; sleep 0.5; done
ask() { curl -s -o /dev/null -w "%{http_code}" -m 15 -H "Authorization: Bearer $OCBOX_LLM_API_KEY" -H "Content-Type: application/json" -d "{\"model\":\"mock\",$1\"messages\":[{\"role\":\"user\",\"content\":\"hi\"}]}" http://ocbox-llm:8080/v1/chat/completions; }
echo "many=$(ask "\"n\":100,")"
for i in 1 2 3; do echo "req$i=$(ask)"; done
start=$(date +%s)
timeout 150 opencode run --standalone "use your tools"
echo "opencode_exit=$?"
[ $(( $(date +%s) - start )) -lt 45 ] && echo "opencode_quick=yes"
for i in $(seq 240); do [ -e .status-done ] && break; sleep 0.5; done
for i in $(seq 240); do [ -e .gateway-new ] && break; sleep 0.5; done
echo "after_restart=$(ask)"
') >"$out" 2>&1 &
lpid=$!
sess=
for _ in $(seq 120); do
	sess=$(ls "$OCBOX_DATA_DIR"/run/llm-sessions/ocbox-"$(basename "$p2")"-*.txt 2>/dev/null | head -1)
	[ -n "$sess" ] && break
	sleep 0.5
done
if [ -n "$sess" ]; then
	line=$(cat "$sess")
	printf '%s requests=2 server-tools=0\n' "$line" >"$sess"
fi
touch "$p2/.limit-set"
for _ in $(seq 400); do grep -q '^opencode_exit=' "$out" && break; kill -0 "$lpid" 2>/dev/null || break; sleep 0.5; done
"$OC" status >"$tmp/status8.txt" 2>&1
docker inspect -f 'log={{.HostConfig.LogConfig.Type}}' "$(basename "${sess:-none}" .txt)" >"$tmp/log8.txt" 2>&1
docker exec ocbox-llm /ocbox-llm usage >"$tmp/usage8.txt" 2>&1
touch "$p2/.status-done"
"$OC" restart >"$tmp/restart8.txt" 2>&1
touch "$p2/.gateway-new"
wait "$lpid"
has "LLM gateway: the session file of the test session was there" "$tmp/usage8.txt" "$(basename "${sess:-none}" .txt)"
has "Docker keeps no log of the session" "$tmp/log8.txt" "log=none"
has "LLM gateway: first request within the limit" "$out" "req1=200"
has "LLM gateway: second request within the limit" "$out" "req2=200"
has "LLM gateway: third request over the limit gets 402" "$out" "req3=402"
has "LLM gateway: a request for 100 answers is refused" "$out" "many=403"
has "LLM gateway: the limit still holds after ocbox restart" "$out" "after_restart=402"
has "OpenCode stops on the limit" "$out" "opencode_exit=1"
has "OpenCode does not retry on the limit" "$out" "opencode_quick=yes"
has "OpenCode shows why" "$out" "requests to the model that this session may send are used up"
has "ocbox status shows the requests and the limit" "$tmp/status8.txt" "2 of 2 requests to the model"
rm -f "$p2/.limit-set" "$p2/.status-done" "$p2/.gateway-new"

if [ "$ipv6" = 1 ]; then
	echo "--- ocbox-egress with IPv6"
	out=$tmp/net6.txt
	docker network inspect ocbox-egress -f 'ipv6={{.EnableIPv6}}' >"$out" 2>&1
	has "ocbox keeps a network that has IPv6" "$out" "ipv6=true"
	docker exec ocbox-proxy cat /run/squid/blocked-dst.txt >"$out" 2>&1
	has "proxy: the IPv6 addresses of that network are among those it never connects to" "$out" "$(egress Subnet | grep :)"
	# An LLM server that has only an IPv6 address: that of this computer in
	# the network. The name of the server leads there once it is in the hosts
	# file of the gateway, which a container in its network shares.
	gw6=$(egress Gateway | grep :)
	mkdir -p "$tmp/llm6/v1"
	echo '{"data": [], "from": "llm6"}' >"$tmp/llm6/v1/models"
	(cd "$tmp/llm6" && exec python3 -m http.server "$mock_port" --bind "$gw6") >/dev/null 2>&1 &
	srv6=$!
	docker run --rm --network container:ocbox-llm --user 0 --entrypoint sh opencode-sandbox-proxy:isolation-test \
		-c "echo '$gw6 host.docker.internal' >/etc/hosts" >"$out" 2>&1
	# shellcheck disable=SC2016  # runs in the sandbox
	session "$p1" "$out" 'curl -s -m 15 -H "Authorization: Bearer $OCBOX_LLM_API_KEY" http://ocbox-llm:8080/v1/models'
	has "LLM gateway: reaches a server that has only an IPv6 address" "$out" '"from": "llm6"'
	kill "$srv6" 2>/dev/null
fi

echo
if [ "$fails" -gt 0 ]; then
	echo "$fails check(s) failed"
	exit 1
fi
echo "all checks passed"
