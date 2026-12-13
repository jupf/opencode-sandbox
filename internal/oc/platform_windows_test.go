//go:build windows

package oc

import (
	"path/filepath"
	"testing"
)

func TestArgValue(t *testing.T) {
	args := []string{"run", "--rm", "-it", "--name", "ocbox-app-1", "img"}
	if got := argValue(args, "--name"); got != "ocbox-app-1" {
		t.Errorf("argValue = %q", got)
	}
	if got := argValue([]string{"run", "--name"}, "--name"); got != "" {
		t.Errorf("flag without value: %q", got)
	}
}

func TestWindowsDefaultDirs(t *testing.T) {
	lookup := env(map[string]string{"APPDATA": `C:\Users\me\AppData\Roaming`, "LOCALAPPDATA": `C:\Users\me\AppData\Local`})
	if got, want := defaultConfigDir(lookup), filepath.Join(`C:\Users\me\AppData\Roaming`, "opencode-sandbox"); got != want {
		t.Errorf("config dir = %q, want %q", got, want)
	}
	if got, want := defaultDataDir(lookup), filepath.Join(`C:\Users\me\AppData\Local`, "opencode-sandbox"); got != want {
		t.Errorf("data dir = %q, want %q", got, want)
	}
}

func TestWindowsContainerPathWired(t *testing.T) {
	if got := ContainerPath(`C:\Users\me\proj`); got != "/c/Users/me/proj" {
		t.Errorf("ContainerPath = %q", got)
	}
}
