//go:build linux

package oc

import "testing"

func TestOnScreen(t *testing.T) {
	for _, tc := range []struct {
		geo    string
		x, y   int
		wanted bool
	}{
		{"1920 1080", 700, 450, true},
		{"1920 1080", 2500, 450, false}, // saved on a second monitor that is gone
		{"1920 1080", 700, 1050, false},
		{"", 700, 450, true}, // unknown display size: trust the saved position
	} {
		if got := onScreen(tc.geo, tc.x, tc.y); got != tc.wanted {
			t.Errorf("onScreen(%q, %d, %d) = %v", tc.geo, tc.x, tc.y, got)
		}
	}
}

func TestCheckWorkdir(t *testing.T) {
	home := "/home/u"
	for _, d := range []string{"/", "/home/u", "/home", "/tmp", "/mnt/c", "/home/u/.ssh", "/home/u/.config/x", "/home/u/.aws"} {
		if _, err := CheckWorkdir(d, home); err == nil {
			t.Errorf("%s should be refused", d)
		}
	}
	for _, d := range []string{"/home/u/projects/app", "/home/u/.configuration-tool", "/srv/repo"} {
		if _, err := CheckWorkdir(d, home); err != nil {
			t.Errorf("%s should be allowed: %v", d, err)
		}
	}
	if w, err := CheckWorkdir("/mnt/c/Users/u/proj", home); err != nil || w == "" {
		t.Errorf("windows path: want warning, got %q %v", w, err)
	}
}
