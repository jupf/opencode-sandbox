//go:build !linux && !windows

package oc

const caseUndoHint = ""

func platformCaseSensitive(string) (bool, error) { return true, nil }
func platformSetCaseSensitive(string) error      { return nil }
func platformShortName(string) string            { return "" }
