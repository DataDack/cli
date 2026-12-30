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
	"unicode"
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
			t.Errorf("command %q disappeared; keep it with a command name in customizations.json or drop it from names.lock on purpose", f[0]+" "+f[1])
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
	want := []string{
		"api-gateway/create-api-domain-name",
		"api-gateway/create-api-mapping",
		"api-gateway/create-api-model",
		"api-gateway/delete-api-domain-name",
		"api-gateway/delete-api-mapping",
		"api-gateway/delete-api-model",
		"api-gateway/get-api-domain-name",
		"api-gateway/get-api-mapping",
		"api-gateway/get-api-model",
		"api-gateway/list-api-domain-names",
		"api-gateway/list-api-mappings",
		"api-gateway/list-api-models",
		"api-gateway/update-api-domain-name",
		"api-gateway/update-api-mapping",
		"api-gateway/update-api-model",
		"automations/create-workflow-credential",
		"automations/create-workflow-template",
		"automations/list-workflow-credential-models",
		"automations/list-workflow-credential-resources",
		"automations/set-workflow-default-version",
		"automations/update-workflow-credential",
		"autoscaling/complete-lifecycle-action",
		"autoscaling/create-lifecycle-hook",
		"autoscaling/delete-lifecycle-hook",
		"autoscaling/list-lifecycle-hooks",
		"autoscaling/record-lifecycle-action-heartbeat",
		"serverless/get-function-url",
		"sso/update-sso-application",
		"sso/update-sso-brand",
		"sso/update-sso-configuration",
	}
	if got := Unsupported(); !reflect.DeepEqual(got, want) {
		t.Errorf("tools that are no command: %v, want %v", got, want)
	}
}

// Every write that talks about money is either confirmed or was looked at and
// found to charge nothing.
func TestMoneyCommandsAreReviewed(t *testing.T) {
	for _, g := range groups(t, Enabled) {
		for i := range g.Tools {
			tool := &g.Tools[i]
			if tool.custom.LeaveOut != "" {
				continue
			}
			if tool.ReadOnly || !moneyWords.MatchString(tool.Description) {
				continue
			}
			if tool.custom.Paid == "" && tool.custom.NotPaid == "" {
				t.Errorf("%s mentions money; set paid or not_paid in customizations.json: %s", tool.Name, tool.Description)
			}
		}
	}
	for _, g := range groups(t, All) {
		for i := range g.Tools {
			if c := g.Tools[i].custom; c.Paid != "" && c.NotPaid != "" {
				t.Errorf("%s is both paid and not_paid", g.Tools[i].Name)
			}
		}
	}
}

// What the CLI adds must point at inputs that exist; a file that names an
// unknown operation or field does not load at all.
func TestModuleFilesNameRealInputs(t *testing.T) {
	for _, g := range groups(t, All) {
		for i := range g.Tools {
			tool := &g.Tools[i]
			has := func(what, in string, of *Tool) {
				if _, ok := of.Input.Properties[in]; !ok {
					t.Errorf("%s: %s names input %q, which %s does not have", tool.Name, what, in, of.Name)
				}
			}
			for in := range tool.custom.Inputs {
				has("customizations", in, tool)
			}
			if tool.waiter != nil {
				has("waiters", tool.waiter.Status.Input, tool)
			}
			for in := range tool.suggest {
				has("completions", in, tool)
				src, how := tool.Suggest(in)
				if src == nil {
					t.Errorf("%s: --%s is suggested from an unknown resource %q", tool.Name, in, how.Resource)
					continue
				}
				if !src.Tool.ReadOnly || src.Tool.Method != "GET" {
					t.Errorf("%s: tab would run %s, which is not a read", tool.Name, src.List)
				}
				for to, from := range how.With {
					has("completions with", to, src.Tool)
					has("completions with", from, tool)
				}
				for _, from := range how.Match {
					has("completions match", from, tool)
				}
				for _, need := range src.Tool.Input.Required {
					if how.With[need] == "" {
						t.Errorf("%s: --%s: %s needs %s, which completions.json does not pass", tool.Name, in, src.List, need)
					}
				}
			}
		}
	}
}

// Every list of an enabled module can be read to its end.
func TestListsHaveAPaginator(t *testing.T) {
	list := regexp.MustCompile(`^(list|search|find)-`)
	for _, g := range groups(t, Enabled) {
		for i := range g.Tools {
			tool := &g.Tools[i]
			if tool.custom.LeaveOut != "" {
				continue
			}
			p := tool.Pages
			if (tool.Method == "GET" && list.MatchString(tool.Name)) != (p != nil) {
				t.Errorf("%s: a list needs an entry in paginators.json, and only a list", tool.Name)
			}
			if p != nil && (p.Input == "" || (p.Style != "page" && p.Style != "cursor")) {
				t.Errorf("%s: paginator %+v", tool.Name, *p)
			}
			for _, in := range []string{"cursor", "next_token"} {
				if _, has := tool.Input.Properties[in]; has && p != nil && p.Style != "cursor" {
					t.Errorf("%s takes a %s, so its paginator is a cursor", tool.Name, in)
				}
			}
		}
	}
}

// noSuggestion are the ids tab cannot list, and why: of any command, or of one
// as "tool input".
var noSuggestion = map[string]string{
	"kms_key_id":                      "no command lists keys",
	"target_id":                       "depends on the route's target type",
	"parent_id":                       "a meter's parent; no list of them",
	"test-launch-template-ecs region": "an AWS region",
	"iam_profile_id":                  "no command lists machine profiles",
	"access_key_id":                   "an AWS key, typed by the person",
	"principal_id":                    "a user, a role or a group",
	"tax_id":                          "typed by the person",
	"national_id":                     "typed by the person",
	"razorpay_payment_id":             "from the payment gateway",
	"resource_id":                     "any kind of resource",
	"installation_id":                 "a GitHub connection; its commands are not enabled yet",
	"get-managed-app-build id":        "builds are listed by app, which this command does not take",
	"get-managed-app-build-logs id":   "builds are listed by app, which this command does not take",
	"cancel-managed-app-build id":     "builds are listed by app, which this command does not take",
	"actor_id":                        "a user or a key",
	"trace_id":                        "copied from an event or an error",
	"request_id":                      "copied from an event or an error",
	"device_id":                       "copied from an event",
	"before_id":                       "copied from the last answer",
	"list-managed-app-cloudtrail-events operation_id": "copied from an event",
	"list-cloudtrail-events trace_id":                 "read from an event",
	"list-cloudtrail-events request_id":               "read from an event",
	"list-cloudtrail-events device_id":                "list-cloudtrail-filter-values lists them",
	"config_id":                                       "environments are listed per application",
	"canned_id":                                       "for support staff",
}

// Every id of an enabled module can be found with tab, so a new command cannot
// arrive without its suggestions.
func TestIDsHaveSuggestions(t *testing.T) {
	id := regexp.MustCompile(`(^|_)ids?$|^(region|zone)$`)
	for _, g := range groups(t, Enabled) {
		for i := range g.Tools {
			tool := &g.Tools[i]
			if tool.custom.LeaveOut != "" {
				continue
			}
			for in, p := range tool.Input.Properties {
				if in == "account_id" || len(p.Enum) > 0 || !id.MatchString(in) || noSuggestion[in] != "" || noSuggestion[tool.Name+" "+in] != "" {
					continue
				}
				if src, _ := tool.Suggest(in); src == nil {
					t.Errorf("%s: --%s has no suggestions; add it to %s/completions.json", tool.Name, tool.Flag(in), g.Name)
				}
			}
		}
	}
}

func TestWaitTarget(t *testing.T) {
	for action, want := range map[string]string{"start": "running", "stop": "stopped", "reboot": "running"} {
		if got := Lookup("vm-power").WaitTarget(map[string]any{"action": action}); got != want {
			t.Errorf("%s waits for %q, want %q", action, got, want)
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

// nested collects the help of the fields inside a JSON input.
func nested(p Property, path string, out map[string]string) {
	if p.Items != nil {
		nested(*p.Items, path, out)
	}
	for n, f := range p.Properties {
		out[path+"."+n] = f.Description
		nested(f, path+"."+n, out)
	}
}

// Help is read by customers. The catalogue's own text is written for an AI
// model or by a server programmer, so a new command needs words of its own.
func TestHelpIsWrittenForPeople(t *testing.T) {
	bad := regexp.MustCompile(`…|[Tt]he caller\b|[Tt]enant\b|POINTER|PATCH|\bPUTs?\b|GET /|\b(202|409)\b|VNet|DataDack (VM|security group|account)|\b[Tt]ools?\b|[Hh]ypervisor|cloud_platform|Fan-out|\bAPI has never\b|validateTLS|service auto-generates|\b(ID|IDs|Addresses) (is|are|defaults)\b|\bNIC\b|[Ii]dempotent\b`)
	snake := regexp.MustCompile(`[a-z]+_[a-z]+_(id|ip)s?\b`)
	for _, g := range groups(t, Enabled) {
		for i := range g.Tools {
			tool := &g.Tools[i]
			if tool.custom.LeaveOut != "" {
				continue
			}
			s := tool.Short()
			if n := len([]rune(s)); n == 0 || n > 66 || strings.HasSuffix(s, ".") || !unicode.IsUpper([]rune(s)[0]) {
				t.Errorf("%s: %q is not a one-line summary; set summary in %s/customizations.json", tool.Name, s, g.Name)
			}
			// The fields inside a JSON input are named as they are written.
			fields := map[string]bool{}
			for _, p := range tool.Input.Properties {
				raw, _ := json.Marshal(p)
				for _, m := range snake.FindAllString(string(raw), -1) {
					fields[m] = true
				}
			}
			texts := map[string]string{"description": tool.Help(), "summary": s}
			for in := range tool.Input.Properties {
				if in == "account_id" {
					continue
				}
				h := tool.InputHelp(in)
				if h == "" {
					t.Errorf("%s: --%s has no help; add it to %s/customizations.json or inputs.json", tool.Name, tool.Flag(in), g.Name)
				}
				texts["--"+tool.Flag(in)] = h
				nested(tool.Input.Properties[in], tool.Flag(in), texts)
			}
			for where, s := range texts {
				if m := bad.FindString(s); m != "" {
					t.Errorf("%s, %s says %q: %s", tool.Name, where, m, s)
				}
				if m := snake.FindString(s); m != "" && !fields[m] {
					t.Errorf("%s, %s names %q, which is not an option: %s", tool.Name, where, m, s)
				}
			}
		}
	}
}

func TestEveryCommandHasASection(t *testing.T) {
	groups, err := Enabled()
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range groups {
		left := map[string]bool{}
		for i := range g.Tools {
			if g.Tools[i].Supported() {
				left[g.Tools[i].Command()] = true
			}
		}
		for _, s := range g.Sections {
			for _, c := range s.Commands {
				if !left[c] {
					t.Errorf("%s/sections.json: %s is there twice, or is no command", g.Name, c)
				}
				delete(left, c)
			}
		}
		for c := range left {
			t.Errorf("%s/sections.json: add %s", g.Name, c)
		}
	}
}

func TestFieldHelpIsReplaced(t *testing.T) {
	p := Property{Type: "array", Items: &Property{Properties: map[string]Property{"peer": {Properties: map[string]Property{"cidr": {Description: "old"}}}}}}
	if !describe(&p, "peer.cidr", "new") || p.Items.Properties["peer"].Properties["cidr"].Description != "new" {
		t.Errorf("not replaced: %+v", p)
	}
	if describe(&p, "peer.port", "new") || describe(&p, "nothing", "new") {
		t.Error("a field that does not exist was described")
	}
}
