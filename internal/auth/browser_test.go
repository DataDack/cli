package auth

import "testing"

// The platform computes the same code (its TestCLIMatchCode has this pair).
func TestMatchCode(t *testing.T) {
	f := &Flow{verifier: "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"}
	if got := f.challenge(); got != "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM" {
		t.Fatal(got)
	}
	if got := f.MatchCode(); got != "LV2H-FKZR" {
		t.Error(got)
	}
}

func TestKeychainIsNotAskedWhereNobodyCanUnlockIt(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/run/user/1000/bus")
	t.Setenv("DISPLAY", ":0")
	t.Setenv("SSH_TTY", "")
	t.Setenv("SSH_CONNECTION", "")
	if !keychainLikely() {
		t.Error("skipped on a desktop")
	}
	t.Setenv("SSH_CONNECTION", "1 2 3 4")
	if keychainLikely() {
		t.Error("asked over SSH")
	}
}
