package cli

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/mattn/go-runewidth"
	"github.com/spf13/cobra"

	"github.com/DataDack/ddack-cli/internal/catalog"
	"github.com/DataDack/ddack-cli/internal/help"
)

func everyCommand(t *testing.T, visit func(*App, *cobra.Command)) {
	t.Helper()
	a := &App{Version: "x", Out: io.Discard, Err: io.Discard, Getenv: func(string) string { return "" }}
	root, err := a.root()
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	var walk func(*cobra.Command)
	walk = func(c *cobra.Command) {
		if c.Hidden {
			return
		}
		n++
		visit(a, c)
		for _, s := range c.Commands() {
			walk(s)
		}
	}
	walk(root)
	if n < 280 {
		t.Errorf("only %d commands", n)
	}
}

func TestEveryPage(t *testing.T) {
	roff := regexp.MustCompile(`^(\.(TH|SH|PP|RS|RE|nf|fi|nh|ad|ds|IP|TP|PD)( |$)|\\&|\\fB|datadack)`)
	everyCommand(t, func(a *App, c *cobra.Command) {
		p := a.helpPage(c)
		text := p.Text(80, false)
		want := []string{"NAME\n", "SYNOPSIS\n", "DESCRIPTION\n", "GLOBAL OPTIONS\n", c.CommandPath()}
		if a.tools[c] != nil {
			want = append(want, "EXAMPLES\n", "COMMAND OPTIONS\n")
		}
		contains(t, text, want...)
		if strings.ContainsAny(text, "`\x1b") {
			t.Errorf("%s: marks are left in the text", c.CommandPath())
		}
		for _, sec := range p.Sections {
			if slices.Contains([]string{"SYNOPSIS", "EXAMPLES", "OPTIONS"}, sec.Title) || strings.Contains(p.Name, " completion ") {
				continue // code is never wrapped
			}
			for l := range strings.Lines(help.Page{Sections: []help.Section{sec}}.Text(80, false)) {
				if w := runewidth.StringWidth(strings.TrimRight(l, "\n")); w > 80 {
					t.Errorf("%s, %s is %d wide: %s", c.CommandPath(), sec.Title, w, l)
				}
			}
		}
		for l := range strings.Lines(p.Man("x")) {
			if l = strings.TrimRight(l, "\n"); !roff.MatchString(l) || strings.ContainsFunc(l, func(r rune) bool { return r > 126 }) {
				t.Errorf("%s: man would misread %q", c.CommandPath(), l)
			}
		}
	})
}

// An example that does not run is worse than none.
func TestExamplesParse(t *testing.T) {
	quoted := regexp.MustCompile(`'[^']*'|"[^"]*"`)
	seen := 0
	everyCommand(t, func(a *App, c *cobra.Command) {
		tool := a.tools[c]
		if tool == nil {
			return
		}
		for _, e := range tool.Examples {
			seen++
			var args []string
			for _, w := range strings.Fields(quoted.ReplaceAllStringFunc(e.Args, func(s string) string {
				return strings.ReplaceAll(s[1:len(s)-1], " ", "\x00")
			})) {
				args = append(args, strings.ReplaceAll(w, "\x00", " "))
			}
			fresh := &App{Getenv: a.Getenv}
			cmd := fresh.toolCmdForTest(tool)
			if err := cmd.ParseFlags(args); err != nil {
				t.Errorf("%s: %s: %v", c.CommandPath(), e.Args, err)
				continue
			}
			if !strings.Contains(e.Args, "file://") && !strings.Contains(e.Args, "--input") {
				if _, err := fresh.arguments(cmd.Flags(), &call{t: tool}); err != nil {
					t.Errorf("%s: %s: %v", c.CommandPath(), e.Args, err)
				}
			}
		}
	})
	if seen < 30 {
		t.Errorf("only %d examples", seen)
	}
}

// toolCmdForTest is a command with the global options, on its own.
func (a *App) toolCmdForTest(t *catalog.Tool) *cobra.Command {
	a.tools = map[*cobra.Command]*catalog.Tool{}
	c := a.toolCmd(t)
	for _, name := range []string{"query", "output", "columns"} {
		c.Flags().String(name, "", "")
	}
	c.Flags().Bool("yes", false, "")
	return c
}

func TestWaysToAskForHelp(t *testing.T) {
	u := newPlatform(t).user(t)
	want := u.want(ExitOK, "compute", "create-vm", "--help").out
	contains(t, want, "datadack compute create-vm - Launch a VM", "[--zone <value>]", "--name (string) [required]", "• monthly")
	for _, args := range [][]string{{"compute", "create-vm", "help"}, {"help", "compute", "create-vm"}, {"compute", "create-vm", "-h"}, {"compute", "create-vm", "help", "--no-pager"}, {"help", "compute", "create-vm", "--no-pager"}} {
		if got := u.want(ExitOK, args...).out; got != want {
			t.Errorf("%v shows another page", args)
		}
	}
	contains(t, u.want(ExitOK).out, "SERVICES", "compute ", "datadack help ")
	contains(t, u.want(ExitOK, "compute").out, "\nVMs\n", "\nSSH KEYS\n", "Launch a VM")
	contains(t, u.want(ExitOK, "help").out, "EXIT STATUS", "ENVIRONMENT")
	for _, arg := range []string{"version", "--version", "-v"} {
		if got := u.want(ExitOK, arg).out; got != "DataDack CLI 9.9.9\n" {
			t.Errorf("%s: %q", arg, got)
		}
	}
	contains(t, u.want(ExitUsage, "versoin").err, "Did you mean:\n  datadack version\n")
	contains(t, u.want(ExitOK, "version", "-o", "json").out, `"platform"`, `"catalogue"`)
	if got := wantsHelp([]string{"compute", "update-vm", "--name", "help"}); got[3] != "help" {
		t.Errorf("a value was taken for a question: %v", got)
	}
}

func TestErrorsAndColour(t *testing.T) {
	u := newPlatform(t).user(t)
	r := u.want(ExitUsage, "compute", "create-vm", "--name", "x")
	if want := "Error: these options are required: --billing-cycle, --image-id, --machine-type-id, --region\n\nTo see the options:\n  datadack compute create-vm help\n"; r.err != want {
		t.Errorf("%q", r.err)
	}
	contains(t, u.want(ExitUsage, "compute", "nope", "--color", "on").err, "\x1b[1;31mError:\x1b[0m")
	u.want(ExitUsage, "whoami", "--color", "blue")
	u.want(ExitUsage, "whoami", "--output", "xml")
	if out := u.want(ExitOK, "help").out; strings.Contains(out, "\x1b") {
		t.Error("colours were sent to a program")
	}
}

func TestPager(t *testing.T) {
	var out strings.Builder
	env := map[string]string{"DATADACK_PAGER": "tr a-z A-Z"}
	a := &App{Out: &out, Err: io.Discard, Width: 80, Getenv: func(k string) string { return env[k] },
		LookupEnv: func(k string) (string, bool) { v, ok := env[k]; return v, ok }}
	for _, c := range []struct {
		pager string
		off   bool
		want  string
	}{{"tr a-z A-Z", false, "HELLO"}, {"", false, "hello"}, {"no-such-pager", false, "hello"}, {"tr a-z A-Z", true, "hello"}} {
		if c.pager == "tr a-z A-Z" {
			if _, err := os.Stat("/usr/bin/tr"); err != nil && !c.off {
				continue
			}
		}
		out.Reset()
		env["DATADACK_PAGER"], a.flags.noPager = c.pager, c.off
		a.page("hello")
		if out.String() != c.want {
			t.Errorf("pager %q: %q, want %q", c.pager, out.String(), c.want)
		}
	}
}

func TestManPages(t *testing.T) {
	u := newPlatform(t).user(t)
	dir := t.TempDir()
	stale, other := filepath.Join(dir, "datadack-gone.1"), filepath.Join(dir, "git.1")
	for _, f := range []string{stale, other} {
		if err := os.WriteFile(f, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	u.want(ExitOK, "man-pages", "--dir", dir)
	if _, err := os.Stat(stale); err == nil {
		t.Error("the page of a command that is gone was kept")
	}
	if _, err := os.Stat(other); err != nil {
		t.Error("somebody else's page was removed")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "datadack-compute-create-vm.1"))
	if err != nil {
		t.Fatal(err)
	}
	contains(t, string(raw), `.TH "DATADACK\-COMPUTE\-CREATE\-VM" "1"`, ".SH OPTIONS")
}
