package oc

import "testing"

func TestKeepVisible(t *testing.T) {
	// 1920×1040 work area, 480×300 dialog: keep 160 px wide, 100 px high
	for _, c := range []struct{ x, y, wx, wy int32 }{
		{700, 300, 700, 300},    // inside: unchanged
		{1700, 300, 1700, 300},  // half out to the right: unchanged
		{1910, 300, 1760, 300},  // a few pixels visible: pulled back in
		{-400, 300, -320, 300},  // left
		{700, 1030, 700, 940},   // bottom
		{700, -50, 700, 0},      // title bar above the top: back down
		{1915, 1035, 1760, 940}, // corner
	} {
		x, y := KeepVisible(c.x, c.y, 480, 300, 0, 0, 1920, 1040)
		if x != c.wx || y != c.wy {
			t.Errorf("KeepVisible(%d,%d) = %d,%d, want %d,%d", c.x, c.y, x, y, c.wx, c.wy)
		}
	}
	// a second monitor left of the primary one (negative coordinates)
	if x, _ := KeepVisible(-1910, 100, 480, 300, -1920, 0, 0, 1040); x != -1910 {
		t.Errorf("on the left monitor: x = %d", x)
	}
}
