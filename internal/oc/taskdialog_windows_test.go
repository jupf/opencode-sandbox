//go:build windows

package oc

import "testing"

// Icons are integer resources: comctl32 reads anything above 0xFFFF as a
// string pointer.
func TestTaskDialogIconsAreIntResources(t *testing.T) {
	for _, icon := range []uintptr{tdInformationIcon, tdShieldIcon} {
		if icon>>16 != 0 {
			t.Errorf("icon %#x is not an integer resource", icon)
		}
	}
}
