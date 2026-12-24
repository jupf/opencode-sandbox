package oc

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
)

// gitConfigDir holds "<container>.gitconfig": what a session gets as its
// ~/.gitconfig. Every session has a file of its own, like its token
// (llmsession.go). With one file for all, a start with OCBOX_GITCONFIG=full
// would hand the whole configuration of the host to every session that
// runs, and the next start would take it away again: each of them has the
// file mounted.
func gitConfigDir(dataDir string) string { return filepath.Join(dataDir, "run", "git-configs") }

// gitConfigFile is the file of the session in container.
func gitConfigFile(dataDir, container string) string {
	return filepath.Join(gitConfigDir(dataDir), container+".gitconfig")
}

// sandboxGitConfig says what the session in container gets as ~/.gitconfig,
// depending on OCBOX_GITCONFIG: mount is the file to mount ("" = none),
// content what ocbox writes there before the session ("" = nothing, mount
// is the user's own file then). By default only the settings in
// safeGitKeys: the host's git config often holds more than the agent should
// read – tokens in url.*.insteadOf or http.extraHeader, credential helpers,
// internal host names.
func (a *App) sandboxGitConfig(home string, git GitRunner, container string) (mount, content string, err error) {
	src := filepath.Join(home, ".gitconfig")
	switch a.S.GitConfig {
	case "none":
		return "", "", nil
	case "", "safe", "full":
	default:
		return "", "", fmt.Errorf("OCBOX_GITCONFIG=%s: must be safe, full or none", a.S.GitConfig)
	}
	full := a.S.GitConfig == "full"
	dir := filepath.Join(a.S.DataDir, "run")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", err
	}
	// git knows best what applies (system and global config, includes,
	// ~/.config/git/config); without git, read ~/.gitconfig ourselves
	if out, err := git(dir, "config", "--list", "--show-scope", "-z"); err == nil {
		if full {
			content = FullGitConfig(parseGitConfigList(out))
		} else {
			content = SafeGitConfig(parseGitConfigList(out))
		}
	} else if full {
		if home != "" && fileExists(src) {
			return src, "", nil
		}
		return "", "", nil
	} else if data, err := os.ReadFile(src); err == nil && home != "" {
		content = SafeGitConfig(parseGitConfigFile(string(data)))
	}
	if content == "" {
		return "", "", nil
	}
	return gitConfigFile(a.S.DataDir, container), content, nil
}

// pruneGitConfigs removes the files of sessions that are gone (ocbox
// killed, machine restarted). Files younger than a minute stay: their
// session may be starting right now.
func pruneGitConfigs(d *Docker, dataDir string) {
	files, _ := filepath.Glob(filepath.Join(gitConfigDir(dataDir), "*.gitconfig"))
	for _, f := range files {
		fi, err := os.Stat(f)
		if err != nil || time.Since(fi.ModTime()) < time.Minute {
			continue
		}
		if !d.Exists("container", strings.TrimSuffix(filepath.Base(f), ".gitconfig")) {
			_ = os.Remove(f)
		}
	}
}

// safeGitKeys are the git settings the sandbox gets from the host: the
// identity for commits and what makes git behave there as on the host –
// above all line endings (with core.autocrlf on the host and not in the
// sandbox, every file looks modified). Nothing that can hold a secret, a
// host name or a command.
var safeGitKeys = []string{
	"user.name", "user.email",
	"core.autocrlf", "core.eol", "core.safecrlf", "core.filemode", "core.ignorecase", "core.quotepath",
	"core.precomposeunicode", "core.symlinks", "core.longpaths",
	"init.defaultbranch",
	"pull.rebase", "pull.ff", "push.default", "push.autosetupremote", "fetch.prune",
	"merge.conflictstyle", "merge.ff", "rebase.autostash", "rebase.autosquash",
	"diff.algorithm", "diff.renames", "diff.colormoved", "color.ui",
}

var gitWord = regexp.MustCompile(`^[A-Za-z0-9_.+-]+$`)

// gitKV is one setting: "section.key" or "section.subsection.key" (section
// and key in lower case) and its value. bare: the key stands without "=".
type gitKV struct {
	key, value string
	bare       bool
}

// splitGitKey splits "section.subsection.key"; the subsection may hold dots
// and is case-sensitive.
func splitGitKey(key string) (section, sub, name string) {
	section, rest, _ := strings.Cut(key, ".")
	if i := strings.LastIndex(rest, "."); i >= 0 {
		sub, name = rest[:i], rest[i+1:]
	} else {
		name = rest
	}
	return strings.ToLower(section), sub, strings.ToLower(name)
}

// parseGitConfigList reads `git config --list --show-scope -z`
// ("<scope>\0<key>\n<value>\0" ...) and keeps the system and global
// settings: a repository config (should git have found one) does not count.
func parseGitConfigList(out string) []gitKV {
	var kvs []gitKV
	f := strings.Split(out, "\x00")
	for i := 0; i+1 < len(f); i += 2 {
		if scope := strings.TrimSpace(f[i]); scope != "system" && scope != "global" {
			continue
		}
		k, v, hasValue := strings.Cut(f[i+1], "\n")
		section, sub, name := splitGitKey(k)
		if sub != "" {
			section += "." + sub
		}
		kvs = append(kvs, gitKV{section + "." + name, v, !hasValue})
	}
	return kvs
}

// parseGitConfigFile reads the plain sections of a git config file
// ([user], [core]; not [url "..."]). Includes are not followed.
func parseGitConfigFile(config string) []gitKV {
	var kvs []gitKV
	section := ""
	for _, line := range strings.Split(config, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			section = strings.ToLower(strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(line, "["), "]")))
			if !gitWord.MatchString(section) {
				section = "" // subsection or garbage
			}
			continue
		}
		if section == "" || line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
			v = v[1 : len(v)-1]
		} else if i := strings.IndexAny(v, "#;"); i >= 0 {
			v = strings.TrimSpace(v[:i])
		}
		kvs = append(kvs, gitKV{section + "." + strings.ToLower(strings.TrimSpace(k)), v, false})
	}
	return kvs
}

// SafeGitConfig writes the settings in safeGitKeys as a git config file (""
// if there are none). Later settings win, as in git. Name and e-mail may be
// any one-line text, everything else must be a plain word (true, input,
// main, zdiff3, ...).
func SafeGitConfig(kvs []gitKV) string {
	vals := map[string]string{}
	for _, kv := range kvs {
		if !slices.Contains(safeGitKeys, kv.key) {
			continue
		}
		if strings.HasPrefix(kv.key, "user.") {
			if kv.value == "" || strings.ContainsAny(kv.value, "\"\\\r\n[]") || strings.IndexFunc(kv.value, unicode.IsControl) >= 0 {
				continue
			}
		} else if !gitWord.MatchString(kv.value) {
			continue
		}
		vals[kv.key] = kv.value
	}
	if len(vals) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("# written by ocbox: the harmless part of the git config on the host (OCBOX_GITCONFIG=full passes all of it)\n")
	section := ""
	for _, key := range safeGitKeys { // grouped by section
		v, ok := vals[key]
		if !ok {
			continue
		}
		sec, name, _ := strings.Cut(key, ".")
		if sec != section {
			section = sec
			b.WriteString("[" + sec + "]\n")
		}
		b.WriteString("\t" + name + " = \"" + v + "\"\n")
	}
	return b.String()
}

var gitName = regexp.MustCompile(`^[a-z0-9-]+$`)

// FullGitConfig writes all settings as a git config file, in their order
// (later ones win and lists stay lists, as in git). Includes are left out:
// git has already read them into the list.
func FullGitConfig(kvs []gitKV) string {
	esc := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\t", `\t`)
	var b strings.Builder
	head := ""
	for _, kv := range kvs {
		section, sub, name := splitGitKey(kv.key)
		if section == "include" || section == "includeif" || !gitName.MatchString(section) || !gitName.MatchString(name) ||
			strings.ContainsAny(sub, "\n\x00") || strings.ContainsAny(kv.value, "\r\x00") {
			continue
		}
		h := "[" + section + "]"
		if sub != "" {
			h = "[" + section + ` "` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(sub) + `"]`
		}
		if h != head {
			head = h
			b.WriteString(h + "\n")
		}
		if kv.bare {
			b.WriteString("\t" + name + "\n")
		} else {
			b.WriteString("\t" + name + ` = "` + esc.Replace(kv.value) + "\"\n")
		}
	}
	if b.Len() == 0 {
		return ""
	}
	return "# written by ocbox: the git config on the host (system and global)\n" + b.String()
}
