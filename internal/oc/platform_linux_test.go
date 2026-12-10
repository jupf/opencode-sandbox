//go:build linux

package oc

import "testing"

func TestPlaceDialog(t *testing.T) {
	// 480×300 dialog on a 1920×1080 screen: keeps 160×100 visible
	for _, tc := range []struct {
		geo    string
		x, y   int
		wx, wy int
		wanted bool
	}{
		{"1920 1080", 700, 450, 700, 450, true},
		{"1920 1080", 1700, 450, 1700, 450, true}, // half out: stays
		{"1920 1080", 1910, 450, 1760, 450, true}, // a few pixels left: pulled in
		{"1920 1080", -470, 450, -320, 450, true}, // left
		{"1920 1080", 700, 1070, 700, 980, true},  // bottom
		{"1920 1080", 2500, 450, 0, 0, false},     // saved on a second monitor that is gone
		{"", 2500, 450, 2500, 450, true},          // unknown display size: trust the saved position
	} {
		x, y, ok := placeDialog(tc.geo, tc.x, tc.y, 480, 300)
		if ok != tc.wanted || ok && (x != tc.wx || y != tc.wy) {
			t.Errorf("placeDialog(%q, %d, %d) = %d, %d, %v", tc.geo, tc.x, tc.y, x, y, ok)
		}
	}
	if geometryValue("WINDOW=1\nX=3\nY=4\nWIDTH=858\nHEIGHT=407\n", "HEIGHT") != 407 {
		t.Error("geometryValue")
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

func TestDialogEnv(t *testing.T) {
	for _, tc := range []struct {
		env  []string
		want bool // LC_ALL=C.UTF-8 added
	}{
		{nil, true},
		{[]string{"LANG=C"}, true},
		{[]string{"LANG=de_DE.UTF-8"}, false},
		{[]string{"LANG=en_US.utf8"}, false},
		{[]string{"LC_ALL=C", "LANG=de_DE.UTF-8"}, true},
		{[]string{"LC_ALL=", "LANG=de_DE.UTF-8"}, false},
	} {
		got := DialogEnv(append([]string(nil), tc.env...))
		if added := len(got) > len(tc.env) && got[len(got)-1] == "LC_ALL=C.UTF-8"; added != tc.want {
			t.Errorf("%v: got %v", tc.env, got)
		}
	}
}
