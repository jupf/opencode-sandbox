package oc

import (
	"fmt"
	"slices"
	"strings"
)

// Help.
//
// `ocbox help` is the overview, `ocbox help <command>` and
// `ocbox <command> --help` explain one command. Without the latter, --help
// behind a command did what the command does with any other word: `ocbox
// allow --help` complained about a host name, `ocbox shell --help` started a
// session.

func (a *App) usage() {
	build := ""
	if a.checkout() != "" {
		build = "  ocbox build [variant...]     build images locally from the repo checkout\n"
	}
	fmt.Fprintf(a.Stdout, `ocbox %s – OpenCode in a Docker sandbox
Only the current directory is mounted.

Every day
  ocbox                        run OpenCode in the current directory
  ocbox -- <args>              the same, <args> go to OpenCode: ocbox -- -c,
                               ocbox -- run "prompt", ocbox -- --help.
                               Nothing in front of -- is passed on
  ocbox --variant <variant>    use another image variant for this start:
                               ocbox --variant node -- -c
  ocbox shell                  bash in the same sandbox (debugging)
  ocbox open <dir> [-- args]   run OpenCode in <dir> (Explorer context menu)
  ocbox status                 proxy, fetcher, LLM gateway and the running
                               sessions with their project and what the web
                               tools wait for

Network
  ocbox blocked [-a] [since]   hosts the proxy denied for this project (-a: all
                               projects; default: last 2h), with the ocbox allow
                               commands for them
  ocbox allow <host>[:port]... allow a host for this project (.domain = with
                               subdomains; without port: 80 and 443 only);
                               without a host: choose from the blocked ones
  ocbox allow -g <host>...     the same for all projects (global)
  ocbox disallow [-g] <host>.. remove a host from the project's or the global
                               allowlist
  ocbox allowlist              show the global and this project's allowlist
  ocbox forward [<port>..]     bring ports of this computer's localhost into
                               the project's sandbox
  ocbox unforward <port>..     remove such ports again
  ocbox log [since]            follow the proxy log
  ocbox fetchlog [since]       follow the log of the web tools
  ocbox approvals              answer the requests of the web tools in this
                               terminal
  ocbox approvals test         show a sample approval dialog (nothing is
                               fetched)

Project
  ocbox project                show variant, allowlist, image and a waiting
                               draft of this project
  ocbox project init [variant] create .sandbox/ with Dockerfile and config
                               templates
  ocbox project apply          take over the agent's draft from .sandbox/draft/
                               (shows the changes, asks once, builds the image)
  ocbox project build          rebuild this project's image
                               (.sandbox/Dockerfile, no cache)
  ocbox homes                  list the project homes (/home/dev of each
                               project) with their size
  ocbox homes rm <name|dir>    remove one (rm --gone: those of projects that
                               are gone)
  ocbox casedir <folder>       create an empty case-sensitive folder for a
                               project (Windows drives)

Setup and maintenance
  ocbox setup [--no-pull]      install ocbox for this user, create missing
                               config, ask for the API keys, pull the images
                               (Windows: also PATH entry and Explorer menu)
  ocbox doctor                 check isolation, LLM server and key, images and
                               the approval dialog; says what is left to do
  ocbox pull [variant]         pull proxy, fetcher, LLM gateway and the variants
                               you have (or one variant) from the registry;
                               ocbox checks for newer ones once a day at a
                               session start and asks
  ocbox update [--check]       install the newest release of ocbox and its
                               images (--check: only say if there is one)
%s  ocbox up | down | restart    start, stop or restart proxy, fetcher and LLM
                               gateway (ocbox restarts them itself when
                               settings or images changed)
  ocbox uninstall [--all]      remove the installed ocbox (Windows: PATH entry
                               and Explorer menu), proxy, fetcher and LLM
                               gateway; config and data stay. --all: also
                               images, project homes, config and data
  ocbox version                version of this wrapper and of the images
  ocbox completion <shell>     tab completion script for bash, zsh, fish or
                               powershell (ocbox setup installs bash and fish;
                               the others: ocbox help completion)

Variants: %s
  default: %s; per project: "variant=java" in .sandbox/config;
  for one start: ocbox --variant java
Config: %s

One command in detail: 'ocbox help <command>' or 'ocbox <command> --help'.
What a warning means: 'ocbox help warnings'.
`, Version, build, strings.Join(Variants, " "), a.S.DefaultVariant, a.S.ConfigDir)
}

// commandHelp is the text of `ocbox help <command>`.
var commandHelp = map[string]string{
	"shell": `ocbox shell [bash args]

Bash in the same sandbox as a session: same image, mounts, network and home.
For trying a build or looking around.

  ocbox shell
  ocbox shell -c "npm test"`,
	"open": `ocbox open <dir> [-- <opencode args>]

Runs OpenCode in <dir> instead of the current directory. What follows --
goes to OpenCode.

  ocbox open ~/projects/shop
  ocbox open ~/projects/shop -- -c`,
	"allow": `ocbox allow [-g] <host>[:port]...
ocbox allow [-g]

Allows programs in the sandbox to reach a host through the proxy, for the
current project (the git root). -g: for all projects, e.g. a repository
manager. It works at once, sessions need no restart.

  .example.com        the domain and its subdomains
  host                ports 80 and 443 only
  host:4000           only this port
  10.1.2.3, 10.0.0.0/8, https://host:8443/x (host and port are taken)

Without a host, ocbox lists what the proxy denied for the project in the
last 2 hours and asks which of them to allow. With a host, it says below
the entry how often the proxy denied it in that time: a name no session
asked for may be a typo, or a guess of the agent.

  ocbox allow registry.example.com
  ocbox allow -g nexus.example.internal:8443`,
	"disallow": `ocbox disallow [-g] <host>[:port]...

Removes hosts from the allowlist of the current project (-g: from your
global list). Hosts built into the proxy image stay.

  ocbox disallow registry.example.com`,
	"allowlist": `ocbox allowlist

Shows the global allowlist (built into the proxy image plus yours) and the
list of the current project. "# added 2026-12-10" behind an entry is the
day 'ocbox allow' put it on your list. Entries do not expire.`,
	"forward": `ocbox forward <port>...
ocbox forward

Brings ports of this computer's localhost into the sandbox of the current
project (the git root): what listens on localhost:<port> here is reachable
as localhost:<port> there, e.g. an app that runs on this computer or a
tunnel. It counts from the next session on. Without a port: lists them.

Only the named ports arrive; the network of the session stays closed. The
agent can use everything the service behind a port offers, and whatever
that service reaches: an app with internet access that runs code from the
project folder is a way out for the agent.

  ocbox forward 3000
  ocbox forward 3000 8811`,
	"unforward": `ocbox unforward <port>...

Removes ports from the host ports of the current project, from the next
session on.

  ocbox unforward 3000`,
	"blocked": `ocbox blocked [-a] [since]

Hosts the proxy denied for the current project, most frequent first, and
below them the 'ocbox allow' lines to copy. First stop when a download
hangs or a tool reports 403.

  -a, --all   all projects, grouped by project
  since       how far back, e.g. 30m, 2h (default), 1d

  ocbox blocked
  ocbox blocked -a 30m`,
	"log": `ocbox log [since]

Follows the log of the proxy (default: from 10 minutes ago). Ctrl-C stops.

  ocbox log 1h`,
	"fetchlog": `ocbox fetchlog [since]

Follows the log of the web tools: every request, who answered it and how
(default: from 1 hour ago). URLs without query values. Ctrl-C stops.`,
	"approvals": `ocbox approvals
ocbox approvals test

Answers the requests of the web tools in this terminal instead of the
dialog: y = allow, a = allow all listed, anything else = deny. For machines
without a dialog; while it runs, it takes over from the sessions.

test shows a sample dialog and prints the answer. Nothing is fetched.`,
	"setup": `ocbox setup [--no-pull]

Installs the running ocbox for this user (no admin rights), creates missing
config files and asks for the LLM API key if none is set, then offers the
web search (provider and its key). With a registry
it pulls the images and then runs 'ocbox doctor'; from a repo checkout it
names the steps that are left (ocbox build, ocbox doctor). Running it again
with a newer ocbox updates it; nothing is overwritten.

  --no-pull   do not pull the images`,
	"uninstall": `ocbox uninstall [--all]

Removes the installed ocbox (Windows: also the PATH entry and the Explorer
menu) and, while no session runs, proxy, fetcher and LLM gateway. Config,
data, images and project homes stay.

  --all   also removes the networks and images of the sandbox, every project
          home (OpenCode history, caches), config (with your API keys) and
          data. Shows what it would remove and asks first.`,
	"build": `ocbox build [variant...]

Builds proxy, fetcher, LLM gateway and the given variants (default: your
default variant) from a checkout of the ocbox repo, with its build.conf and
models.jsonc. The checkout is the one ocbox was installed from (OCBOX_REPO
in your settings file) or the one this ocbox lies in, never the current
folder. Without a checkout there is nothing to build, and the overview does
not list the command. The image of a project: ocbox project build.

  ocbox build java node`,
	"project": `ocbox project
ocbox project init [variant]
ocbox project apply
ocbox project build

Without a word: variant, allowlist and image of the current project, and
whether a draft of the agent is waiting.

init    creates .sandbox/ with templates for Dockerfile, config and
        allowlist.txt (variant: the image variant the project starts from)
apply   takes over the agent's draft from .sandbox/draft/: shows all
        changes, asks once, allows the hosts and builds the image
build   rebuilds the image from .sandbox/Dockerfile without the Docker
        cache, e.g. for fresh packages

  ocbox project init java`,
	"pull": `ocbox pull [variant]

Pulls proxy, fetcher, LLM gateway and every image variant you already have
from the registry, or one named variant. Proxy, fetcher and LLM gateway
restart with the new images when no session is running.

  ocbox pull
  ocbox pull java`,
	"update": `ocbox update [--no-pull]
ocbox update --check

Gets the newest release of ocbox from where your team's installer gets it,
checks its SHA256 checksum and runs its 'ocbox setup': that replaces the
installed ocbox and pulls the images of the new version (--no-pull: not
now). A release of ocbox runs only the images released with it, so newer
images come this way. --check only asks the registry whether there is a
newer release; ocbox asks that once a day at a session start, too. Builds
from a checkout have no download address: update the checkout and build.

  ocbox update`,
	"homes": `ocbox homes
ocbox homes rm <name|project dir>...
ocbox homes rm --gone

Every project has its own /home/dev in the sandbox: OpenCode history and
package caches. Lists them with their size, or removes some (the history
and caches of that project are lost).

  ocbox homes rm shop-1a2b3c4d
  ocbox homes rm ~/projects/shop
  ocbox homes rm --gone       those whose project directory is gone`,
	"casedir": `ocbox casedir <folder>

Windows drives only: creates an empty case-sensitive folder. Clone the
project into it, so that .GIT/config is no way around the protection of
.git/config.

  ocbox casedir C:\dev\shop-cs`,
	"up": `ocbox up

Starts proxy, fetcher and LLM gateway if they are not running. A session
start does that itself.`,
	"down": `ocbox down

Stops proxy, fetcher and LLM gateway. Open sessions keep running, but
without network, model and web tools until 'ocbox up' or the next session
start.`,
	"restart": `ocbox restart

Stops and starts proxy, fetcher and LLM gateway, e.g. after changing the
env file. Open sessions lose the network for a moment, and what the web
tools were waiting for. ocbox does this itself at the next start when
settings or images changed and no session is running.`,
	"status": `ocbox status

Shows whether proxy, fetcher and LLM gateway run, and every running session
with its project folder, image, how many requests it sent to the model (and
its limits, if it has any) and how many requests of the web tools wait for
your answer. The LLM gateway counts in memory: after a restart of it the
counts start at 0.`,
	"doctor": `ocbox doctor

Checks that the sandbox cannot get out (direct access, DNS, the host,
another name in the TLS handshake of a tunnel to an allowlisted host), that
proxy, fetcher and LLM gateway work, that the LLM server is reachable and
accepts the key, whether the registry has newer images and how the requests
of the web tools are answered. The checks run with your extra docker
arguments (OCBOX_DOCKER_ARGS); doctor names them and the settings that come
from the environment. Lines marked (!) need attention; the last lines sum
it up. It fails only when the isolation does not hold.`,
	"version": `ocbox version

Version of ocbox, and the OpenCode version and age of the image of your
default variant.`,
	"completion": `ocbox completion bash|zsh|fish|powershell

Prints the tab completion script for a shell. 'ocbox setup' installs it for
bash and fish. The others need one line in the file the shell reads at start:

  source <(ocbox completion zsh)      in ~/.zshrc, after compinit
  ocbox completion powershell | Out-String | Invoke-Expression
                                      in the PowerShell profile
                                      (notepad $PROFILE)`,
	"help": `ocbox help [command]
ocbox help warnings

The overview of all commands, one command in detail, or what the warnings
of ocbox mean.`,
}

// helpPages are the pages of `ocbox help <word>` that are no command.
var helpPages = map[string]string{
	"warnings": `What the warnings and refusals of ocbox mean. Each of them says what to
do in its 'do:' line; this page says why.

Git on this computer
  Git runs what the config and hooks of a repository say: a 'git status' is
  enough, also the one of a shell prompt or an editor. ocbox mounts config
  and hooks of the repositories in the folder read-only.

  new git repositories ...
  new git repository or worktree while another session runs here
      A repository that was not there before has a config and hooks the
      sandbox could write. If you did not create it, the agent did.
  rebase, cherry-pick or revert still in progress
      The sandbox can write the todo list of such an operation, and
      '--continue' on this computer runs its 'exec' lines.
  this drive ignores letter case
  folders made case-sensitive, folders no longer case-sensitive
  folder is case-sensitive now
      On such a drive .GIT/config is the same file as .git/config, but
      the read-only mount only covers the one spelling. ocbox makes the
      folders of the protected files case-sensitive at the start. Windows
      programs then need the exact spelling of the names in there; undo:
      fsutil file setCaseSensitiveInfo <folder> disable. If the setting
      is gone after a session, the sandbox may have written config or
      hooks through another spelling.
  unused config.worktree with content
      Git reads .git/config.worktree only once the repository turns
      extensions.worktreeConfig on ('git sparse-checkout' does that by
      itself). ocbox mounts the file read-only in every session, but one
      the sandbox wrote before could set core.fsmonitor or hooksPath.
  symlink on the way to a file ..., symlink where ocbox mounts ...
  a .git file points ..., a file points git at another folder
  git include missing, git include under another spelling
  git config has include lines
      A start that ocbox refuses. It can only protect a file where git
      reads it. A symlink on the way, a pointer to another folder or an
      included file that does not exist yet could lead git to a file the
      sandbox writes. Which files a config includes, git itself says:
      without git on this computer ocbox cannot follow include lines.
  file too large for ocbox to check
      A start that ocbox refuses. The sandbox, or a repository from
      elsewhere, can have written what ocbox reads at a start: .git
      files and git configs in the folder, .sandbox/config and
      .sandbox/allowlist.txt. Real ones are small. ocbox reads them
      only up to a limit, and takes only so much of what git lists
      from a config: a huge file would otherwise use up the memory of
      every start in the folder.
  core.hooksPath is this folder, hooks folder under another spelling
      Git runs the hooks from the folder core.hooksPath names. ocbox
      mounts it read-only when it lies in the project (and creates it if
      it is missing). It cannot do that for the project folder itself or
      under a spelling that is not the one on disk.

Editor
  editor settings created by the session
      An editor runs what it finds in .vscode and .idea (tasks, launch
      configurations, tool paths). From the next start on these folders
      are read-only in the sandbox.

Home of the project
  OpenCode config in the sandbox home changed
      Every project has a home of its own that the sandbox writes. From
      its folder .config/opencode OpenCode loads agents, commands,
      plugins and an AGENTS.md in every later session of the project.
      What a web page or a file talked the agent into leaving there is
      still at work next time. ocbox names files that are new or changed
      there; 'ocbox homes rm' starts the home again from nothing
      (history and caches of the project go with it).

LLM server
  the LLM server is on the allowlist
  entry ignored: it names the LLM server
  LLM server not added: it never goes on the allowlist
  an allowlist file of the proxy image names the LLM server
      The sandbox reaches the LLM server through the LLM gateway, which
      holds the key and forwards model requests only. On the allowlist
      every path of the server would be open to the agent.

Images
  images not built or pulled by ocbox
      The images are what makes the sandbox: the proxy, the web tools, the
      LLM gateway with your key. Their names are only pointers in Docker,
      and other programs can move them: 'docker compose build' in a
      project whose compose file names the image, 'docker load' or
      'docker tag'. ocbox records the ID of what it builds and pulls, and
      asks before it starts an image with another ID. 'first seen': it
      has no ID for this name yet. 'was': the name stood for another
      image before. After a yes ocbox takes the image as its own.
  container runs an image that ocbox does not know
      Proxy, fetcher or LLM gateway was started from an image that is not
      one of ocbox. No new session uses it; 'ocbox restart' replaces it.

What weakens the sandbox from outside
  extra docker arguments switch off parts of the sandbox
      OCBOX_DOCKER_ARGS reaches 'docker run' as it is. Options such as
      --privileged, --network or -v take away what makes the sandbox.
  settings from the environment win over the settings file
      A variable such as OCBOX_DOCKER_ARGS changes the sandbox without a
      line in your settings file. An editor can set variables for the
      terminals it opens, from settings that lie in the project. Named
      is also a variable that puts the folders of ocbox or your home
      folder somewhere else than your user account has them, such as
      XDG_CONFIG_HOME: the settings file itself is then read from there.
  the sandbox runs as root
      On Linux the sandbox runs with the user id of whoever starts ocbox.
      As root, a hole in the kernel or in Docker would end as root on
      this computer.

A start waits for Enter when a folder shows a warning for the first time.`,
}

// CommandHelp prints the help of one command.
func (a *App) CommandHelp(cmd string) error {
	text, ok := commandHelp[cmd]
	if !ok {
		text, ok = helpPages[cmd]
	}
	if !ok {
		if near := nearCommand(cmd, a.commands()); near != "" {
			return note("no help for %q", cmd).do("ocbox help %s", near)
		}
		return note("no help for %q", cmd).do("'ocbox help' lists the commands (the help of OpenCode: ocbox -- --help)")
	}
	fmt.Fprintln(a.Stdout, text)
	return nil
}

// wantsHelp: the arguments of an ocbox command ask for its help. shell and
// open hand their arguments on, so only the first one counts there.
func wantsHelp(cmd string, rest []string) bool {
	isHelp := func(s string) bool { return s == "-h" || s == "--help" }
	if len(rest) == 0 || !slices.Contains(ocCommands, cmd) {
		return false
	}
	if cmd == "shell" || cmd == "open" {
		return isHelp(rest[0])
	}
	return slices.ContainsFunc(rest, isHelp)
}
