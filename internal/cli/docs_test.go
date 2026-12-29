package cli

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/DataDack/cli/internal/catalog"
)

func TestDocsJSON(t *testing.T) {
	u := newPlatform(t).user(t)
	raw := u.want(ExitOK, "docs-json").out
	if again := u.want(ExitOK, "docs-json").out; again != raw {
		t.Error("two runs differ")
	}
	if strings.Contains(raw, `\u003c`) || !strings.Contains(raw, "--name <value>") {
		t.Error("< and > are escaped")
	}
	var any any
	if err := json.Unmarshal([]byte(raw), &any); err != nil {
		t.Fatal(err)
	}
	noNulls(t, "", any)
	var d docs
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		t.Fatal(err)
	}

	groups, err := catalog.Enabled()
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Modules) != len(groups) {
		t.Fatalf("%d modules, want %d", len(d.Modules), len(groups))
	}
	known := map[string]bool{}
	for i, m := range d.Modules {
		if m.ID != groups[i].Name {
			t.Errorf("module %d is %s, want %s", i, m.ID, groups[i].Name)
		}
		var listed, got, want []string
		for _, s := range m.Sections {
			listed = append(listed, s.Commands...)
		}
		for _, c := range m.Commands {
			got = append(got, c.Name)
			known[m.ID+" "+c.Name] = true
		}
		for _, tool := range groups[i].Tools {
			if tool.Supported() {
				want = append(want, tool.Command())
			}
		}
		for _, l := range [][]string{listed, got, want} {
			slices.Sort(l)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: commands are missing or extra", m.ID)
		}
		if !slices.Equal(listed, got) {
			t.Errorf("%s: a command is not in exactly one section", m.ID)
		}
	}
	for _, m := range d.Modules {
		for _, c := range m.Commands {
			if c.Summary == "" || len(c.Description) == 0 || len(c.Examples) == 0 {
				t.Errorf("%s %s: no summary, description or example", m.ID, c.Name)
			}
			for _, o := range c.Options {
				if strings.TrimSpace(strings.Join(o.Help, "")) == "" {
					t.Errorf("%s %s %s has no help", m.ID, c.Name, o.Name)
				}
			}
			for _, s := range c.SeeAlso {
				if !known[s.Module+" "+s.Command] {
					t.Errorf("%s %s points to %s %s, which does not exist", m.ID, c.Name, s.Module, s.Command)
				}
			}
		}
	}

	vm := d.command(t, "compute", "create-vm")
	var must []string
	for _, o := range vm.Options {
		if o.Required {
			must = append(must, o.Name)
		}
		if o.Name == "--billing-cycle" && !slices.Equal(o.Values, []string{"hourly", "monthly"}) {
			t.Errorf("--billing-cycle takes %v", o.Values)
		}
	}
	if want := []string{"--billing-cycle", "--image-id", "--machine-type-id", "--name", "--region"}; !slices.Equal(must, want) {
		t.Errorf("create-vm requires %v, want %v", must, want)
	}
	if !vm.Paid || vm.Confirm {
		t.Error("create-vm charges the wallet and asks for no id")
	}
	if c := d.command(t, "compute", "delete-vm"); !c.Confirm {
		t.Error("delete-vm asks for the id")
	}

	var setup []string
	for _, s := range d.Setup {
		setup = append(setup, s.Name)
	}
	if want := []string{"login", "logout", "whoami", "token", "configure", "update", "version", "completion"}; !slices.Equal(setup, want) {
		t.Errorf("setup commands are %v, want %v", setup, want)
	}
}

func (d docs) command(t *testing.T, module, name string) docsCommand {
	t.Helper()
	for _, m := range d.Modules {
		for _, c := range m.Commands {
			if m.ID == module && c.Name == name {
				return c
			}
		}
	}
	t.Fatalf("no command %s %s", module, name)
	return docsCommand{}
}

func noNulls(t *testing.T, at string, v any) {
	switch v := v.(type) {
	case nil:
		t.Errorf("%s is null", at)
	case map[string]any:
		for k, x := range v {
			noNulls(t, at+"."+k, x)
		}
	case []any:
		for _, x := range v {
			noNulls(t, at+"[]", x)
		}
	}
}

// The text of every page reads well: the words cut out of the catalogue's
// descriptions leave no broken letter and no "a account" behind.
func TestDocsText(t *testing.T) {
	out := newPlatform(t).user(t).want(ExitOK, "docs-json").out
	for _, bad := range []string{"\ufffd", " a account"} {
		if strings.Contains(out, bad) {
			t.Errorf("docs-json holds %q", bad)
		}
	}
}
