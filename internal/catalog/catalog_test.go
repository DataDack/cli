package catalog

import (
	"encoding/json"
	"flag"
	"os"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite names.lock")

func groups(t *testing.T, f func() ([]Group, error)) []Group {
	t.Helper()
	g, err := f()
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// Every vendored group must be able to become commands, not only the enabled
// ones, so switching one on is a one-line change.
func TestNoNameCollisions(t *testing.T) {
	ok := regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)
	for _, g := range groups(t, All) {
		seen := map[string]string{}
		for i := range g.Tools {
			tool := &g.Tools[i]
			name := tool.Command()
			if !ok.MatchString(name) {
				t.Errorf("%s: %q is not a usable command name", g.Name, name)
			}
			if prev := seen[name]; prev != "" {
				t.Errorf("%s: %s and %s are both %q", g.Name, prev, tool.Name, name)
			}
			seen[name] = tool.Name
			flags := map[string]string{}
			for in := range tool.Input.Properties {
				if in == "account_id" {
					continue
				}
				f := tool.Flag(in)
				if !ok.MatchString(f) {
					t.Errorf("%s: input %s makes flag %q", tool.Name, in, f)
				}
				if GlobalFlags[f] {
					t.Errorf("%s: input %s collides with the global --%s", tool.Name, in, f)
				}
				if prev := flags[f]; prev != "" {
					t.Errorf("%s: inputs %s and %s are both --%s", tool.Name, prev, in, f)
				}
				flags[f] = in
			}
		}
	}
}

// names.lock is the list of commands and flags people have in scripts. Adding
// to it is fine (go test ./internal/catalog -update); losing a line breaks
// somebody, so it has to be a decision.
func TestNamesAreStable(t *testing.T) {
	var now []string
	for _, g := range groups(t, Enabled) {
		for i := range g.Tools {
			tool := &g.Tools[i]
			line := g.Name + " " + tool.Command()
			var flags []string
			for in := range tool.Input.Properties {
				if in == "account_id" {
					continue
				}
				f := "--" + tool.Flag(in)
				if IsSecret(in) {
					f += "-stdin"
				}
				flags = append(flags, f)
			}
			sort.Strings(flags)
			now = append(now, strings.TrimSpace(line+" "+strings.Join(flags, " ")))
		}
	}
	sort.Strings(now)
	if *update {
		if err := os.WriteFile("names.lock", []byte(strings.Join(now, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	raw, err := os.ReadFile("names.lock")
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]map[string]bool{}
	for _, l := range now {
		f := strings.Fields(l)
		have[f[0]+" "+f[1]] = map[string]bool{}
		for _, x := range f[2:] {
			have[f[0]+" "+f[1]][x] = true
		}
	}
	locked := strings.TrimSpace(string(raw))
	for _, l := range strings.Split(locked, "\n") {
		f := strings.Fields(l)
		flags, ok := have[f[0]+" "+f[1]]
		if !ok {
			t.Errorf("command %q disappeared; keep it with renamedCommands or drop it from names.lock on purpose", f[0]+" "+f[1])
			continue
		}
		for _, x := range f[2:] {
			if !flags[x] {
				t.Errorf("%s %s lost %s", f[0], f[1], x)
			}
		}
	}
	if locked != strings.Join(now, "\n") && !t.Failed() {
		t.Error("new commands or flags: run go test ./internal/catalog -update and commit names.lock")
	}
}

func TestUnsupportedToolsAreKnown(t *testing.T) {
	want := []string{"sso/update-sso-application", "sso/update-sso-brand", "sso/update-sso-configuration"}
	if got := Unsupported(); !reflect.DeepEqual(got, want) {
		t.Errorf("tools with no request template: %v, want %v", got, want)
	}
}

// Every write that talks about money is either confirmed or was looked at and
// found to charge nothing.
func TestMoneyCommandsAreReviewed(t *testing.T) {
	for _, g := range groups(t, Enabled) {
		for i := range g.Tools {
			tool := &g.Tools[i]
			if tool.ReadOnly || !moneyWords.MatchString(tool.Description) {
				continue
			}
			if paid[tool.Name] == "" && notPaid[tool.Name] == "" {
				t.Errorf("%s mentions money; add it to paid or notPaid: %s", tool.Name, tool.Description)
			}
		}
	}
	for name := range paid {
		if Lookup(name) == nil {
			t.Errorf("paid names %s, which is not in the catalogue", name)
		}
		if notPaid[name] != "" {
			t.Errorf("%s is both paid and notPaid", name)
		}
	}
}

func TestOverridesNameRealTools(t *testing.T) {
	check := func(table, name string) {
		if Lookup(name) == nil {
			t.Errorf("%s names %s, which is not in the catalogue", table, name)
		}
	}
	for n := range renamedCommands {
		check("renamedCommands", n)
	}
	for n := range descriptions {
		check("descriptions", n)
	}
	for n := range notPaid {
		check("notPaid", n)
	}
	for n := range alsoDestructive {
		check("alsoDestructive", n)
	}
	for n := range waitFor {
		check("waitFor", n)
	}
	for n := range toolMoney {
		check("toolMoney", n)
	}
	for _, m := range []map[string]map[string]string{renamedInputs, inputHelp} {
		for n, ins := range m {
			check("inputs", n)
			for in := range ins {
				if _, ok := Lookup(n).Input.Properties[in]; !ok {
					t.Errorf("%s has no input %s", n, in)
				}
			}
		}
	}
}

// Amounts are ₹ to a customer. "Welcome credit" is a product name and "credit"
// as the opposite of a debit is fine; counting in "credits" is not. Permission
// names are identifiers and stay.
func TestHelpNeverCountsInCredits(t *testing.T) {
	bad := regexp.MustCompile(`(?i)\bcredits\b|\bcr\b|wallet credit|credit wallet`)
	for _, g := range groups(t, Enabled) {
		for i := range g.Tools {
			tool := &g.Tools[i]
			help, _, _ := strings.Cut(tool.Help(), "\n\nPermission: ")
			texts := []string{tool.Command(), help, tool.Short()}
			for in := range tool.Input.Properties {
				texts = append(texts, tool.Flag(in), tool.InputHelp(in))
			}
			for _, s := range texts {
				if bad.MatchString(s) {
					t.Errorf("%s says %q", tool.Name, s)
				}
				if strings.Contains(s, "confirm with the person") || strings.Contains(s, "Confirm with the person") {
					t.Errorf("%s talks to an AI model: %q", tool.Name, s)
				}
			}
		}
	}
}

func TestRetryIsLimitedToIdempotentRoutes(t *testing.T) {
	for _, c := range []struct {
		method, path string
		want         bool
	}{
		{"POST", "/api/v1/vpc/networks", true},
		{"POST", "/api/v1/vpc/staticips/1/assign?x=1", true},
		{"PUT", "/api/v1/vpc/subnets/1", true},
		{"DELETE", "/api/v1/vpc/subnets/1", false},
		{"POST", "/api/v1/compute/instances", true},
		{"POST", "/api/v1/compute/instances/", true},
		{"POST", "/api/v1/compute/instances/1/billing-cycle", true},
		{"PUT", "/api/v1/compute/instances/1", false},
		{"PUT", "/api/v1/vpc/ipsets/1", true},
		{"PUT", "/api/v1/vpc/ipsets/managed", false},
		{"POST", "/api/v1/vpc/networksx", false},
		{"POST", "/api/v1/billing/credits/purchase", false},
	} {
		if got := HonoursIdempotency(c.method, c.path); got != c.want {
			t.Errorf("%s %s: %v, want %v", c.method, c.path, got, c.want)
		}
	}
}

func args(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestBuild(t *testing.T) {
	r, err := Build(Lookup("vm-power").Request, args(t, `{"instance_id":"a/b","action":"stop"}`))
	if err != nil || r.Path != "/api/v1/compute/instances/a%2Fb/actions/stop" || string(r.Body) != "{}" {
		t.Errorf("vm-power: %+v %v", r, err)
	}
	r, err = Build(Lookup("update-vm").Request, args(t, `{"instance_id":"i","termination_protection":false}`))
	if err != nil || string(r.Body) != `{"termination_protection":false}` {
		t.Errorf("an input that was not given must be left out: %s %v", r.Body, err)
	}
	r, err = Build(Lookup("list-vms").Request, nil)
	if err != nil || r.Path != "/api/v1/compute/instances?limit=100&page=1" {
		t.Errorf("list-vms: %v %v", r, err)
	}
	if _, err = Build(Lookup("get-vm").Request, nil); err == nil {
		t.Error("a missing path input must be refused")
	}
	for _, id := range []string{"", ".", ".."} {
		if _, err = Build(Lookup("delete-vm").Request, map[string]any{"instance_id": id}); err == nil {
			t.Errorf("id %q would address another route", id)
		}
	}
}

func TestGetter(t *testing.T) {
	for name, want := range map[string]string{
		"create-vm": "get-vm", "vm-power": "get-vm", "delete-vm": "get-vm", "attach-disk": "get-disk",
		"detach-vm-security-group": "get-vm", "create-snapshot-schedule": "get-snapshot-schedule", "create-nat-gateway": "get-nat-gateway",
	} {
		get, _, _ := Lookup(name).Getter()
		if get == nil || get.Name != want {
			t.Errorf("%s is watched with %v, want %s", name, get, want)
		}
	}
}
