package cli

import (
	"os/exec"
	"strings"
	"testing"
)

func TestTabPutsSuggestionsUnderHeadings(t *testing.T) {
	u := newPlatform(t).user(t)
	plain := strings.Join(u.tab("networking", ""), "\n")
	contains(t, plain, "list-vpcs\tList VPCs")
	u.env["DATADACK_TAB"] = "bash"
	contains(t, strings.Join(u.tab("networking", ""), "\n"), "list-vpcs\tVPCs\tList VPCs\nget-vpc\tVPCs\t", "delete-nat-gateway\tNAT GATEWAYS\t")
	contains(t, strings.Join(u.tab(""), "\n"), "compute\tSERVICES\tVirtual machines", "login\tSETUP\t", "help\tSETUP\t")
	contains(t, strings.Join(u.tab("login", "--"), "\n"), "--key\tOPTIONS\tSign in with", "--output\tGLOBAL OPTIONS\tOutput format")
	for _, last := range []string{"", "--"} { // our list, and cobra's
		all := strings.Join(u.tab("compute", "create-vm", last), "\n")
		contains(t, all, "--name\tREQUIRED\tName of the VM", "--user-data\tOPTIONS\tcloud-init")
		if strings.Contains(all, "(required)") || strings.Contains(all, "repeat for more") {
			t.Errorf("%s", all)
		}
	}
	// Headings belong to a tab press and nothing else.
	if out := u.want(ExitOK, "networking").out; strings.Contains(out, "\t") {
		t.Errorf("%s", out)
	}
}

// The script is run by a real bash, with the suggestions filled in.
func TestBashDrawsTheList(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	u := newPlatform(t).user(t)
	script := u.want(ExitOK, "completion", "bash").out
	draw := func(setup string) string {
		cmd := exec.Command(bash, "--norc", "--noprofile", "-c", script+`
			compopt() { :; }
			COLUMNS=60
			`+setup+`
			__datadack_format_comp_descriptions 6
			printf '%s\n' "${COMPREPLY[@]}"`)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
		for i := range lines {
			lines[i] = strings.TrimRight(lines[i], " ")
		}
		return strings.Join(lines, "\n")
	}
	entries := `COMPREPLY=($'--help\tGLOBAL OPTIONS\tHelp' $'--b\tREQUIRED\tA text that is far too long to fit on one line of this terminal' $'--c\tOPTIONS\tC' $'--d\tREQUIRED\tD');`
	want := "REQUIRED\n  --b     A text that is far too long to fit on one line o…\n  --d     D\n\nOPTIONS\n  --c     C\n\nGLOBAL OPTIONS\n  --help  Help"
	if got := draw(entries + "COMP_TYPE=63 cur=--"); got != want {
		t.Errorf("listed:\n%s\nwant:\n%s", got, want)
	}
	// What may land on the command line has no headings and no indent.
	for _, how := range []string{"COMP_TYPE=9 cur=--", "COMP_TYPE=33 cur=--", "cur=--", "COMP_TYPE=63 cur=--b"} {
		if got := draw(entries + how); strings.Contains(got, "REQUIRED") || !strings.HasPrefix(got, "--b     A text") {
			t.Errorf("%s:\n%s", how, got)
		}
	}
	if got := draw(`COMPREPLY=($'VM-1\tweb, running' $'VM-2\tdb'); COMP_TYPE=63 cur=`); got != "VM-1    web, running\nVM-2    db" {
		t.Errorf("without headings:\n%s", got)
	}
}
