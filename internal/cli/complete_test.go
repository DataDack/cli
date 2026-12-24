package cli

import (
	"slices"
	"strings"
	"testing"
)

// tab is what the shell is told for a command line that ends at the cursor.
func (u *person) tab(words ...string) []string {
	u.t.Helper()
	r := u.want(ExitOK, append([]string{"__complete"}, words...)...)
	lines := strings.Split(strings.TrimSpace(r.out), "\n")
	return lines[:len(lines)-1] // the last one is the directive
}

func values(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i], _, _ = strings.Cut(l, "\t")
	}
	return out
}

func TestTabOffersModulesCommandsAndFlagsSignedOut(t *testing.T) {
	p := newPlatform(t)
	u := p.user(t)
	u.env["DATADACK_ACCESS_KEY"] = ""
	for _, c := range []struct {
		words []string
		want  string
	}{
		{[]string{""}, "compute"},
		{[]string{"comp"}, "compute"},
		{[]string{"compute", ""}, "create-vm"},
		{[]string{"compute", "create-"}, "create-vm"},
		{[]string{"networking", "create-v"}, "create-vpc"},
		{[]string{"compute", "create-vm", "--mach"}, "--machine-type-id"},
		{[]string{"compute", "vm-power", "--action", ""}, "stop"},
		{[]string{"compute", "list-vms", "--output", ""}, "json"},
	} {
		if got := values(u.tab(c.words...)); !slices.Contains(got, c.want) {
			t.Errorf("%q: %v has no %s", c.words, got, c.want)
		}
	}
	// A space after the command: its flags, required ones first, given ones gone.
	got := values(u.tab("compute", "vm-power", ""))
	if len(got) < 3 || got[0] != "--action" || got[1] != "--instance-id" || !slices.Contains(got, "--wait") {
		t.Errorf("%v", got)
	}
	if got := values(u.tab("compute", "vm-power", "--action", "stop", "")); got[0] != "--instance-id" || slices.Contains(got, "--action") {
		t.Errorf("%v", got)
	}
	for _, words := range [][]string{{"compute", "vm-power", ""}, {"compute", "vm-power", "--"}} {
		contains(t, strings.Join(u.tab(words...), "\n"), "--instance-id\t(required) ")
	}
	contains(t, strings.Join(u.tab("compute", "get-vm", "--instance-id", ""), "\n"), "datadack login")
	if len(p.got) != 0 {
		t.Errorf("signed out, but %d requests were sent", len(p.got))
	}
}

func TestTabOffersValues(t *testing.T) {
	p := newPlatform(t)
	u := p.user(t)
	p.on("GET /api/v1/compute/instances?limit=100&page=1", ok(`[
		{"id":"i-1","name":"web\u001b[31m\tone","status":"running","zone":"z"},
		{"id":"i-2; rm -rf ~","name":"bad"},{"id":"$(id)"},{"id":"-rf"},{"name":"no id"}]`))
	if got := u.tab("compute", "delete-vm", "--instance-id", ""); len(got) != 1 || !strings.HasPrefix(got[0], "i-1\tweb") || strings.ContainsRune(got[0], 0x1b) || !strings.HasSuffix(got[0], ", running, z") {
		t.Errorf("only usable ids, with clean text beside them: %q", got)
	}

	// Another module's list, narrowed by what is typed.
	p.on("GET /api/v1/vpc/subnets?limit=100&page=1&vpc_id=v-1", ok(`[{"id":"s-1","name":"a","cidr":"10.0.0.0/24"}]`))
	if got := values(u.tab("compute", "create-vm", "--vpc-id", "v-1", "--subnet-id", "")); !slices.Equal(got, []string{"s-1"}) {
		t.Errorf("subnets of the VPC: %v", got)
	}
	p.on("GET /api/v1/vpc/securitygroups?limit=100&page=1", ok(`[{"id":"g-1","vpc_id":"v-1"},{"id":"g-2","vpc_id":"v-2"},{"id":"g-3","vpc_id":"v-1"}]`))
	if got := values(u.tab("compute", "create-vm", "--vpc-id", "v-1", "--security-group-ids", "g-1", "--security-group-ids", "")); !slices.Equal(got, []string{"g-3"}) {
		t.Errorf("groups of the VPC not given yet: %v", got)
	}

	// Rows inside rows, and rows inside one object.
	p.on("GET /api/v1/platform/infra/catalog/images", ok(`[{"display_name":"Ubuntu","versions":[{"id":"img-1","name":"24.04"},{"id":"img-2","name":"22.04"}]}]`))
	if got := u.tab("compute", "create-vm", "--image-id", ""); len(got) != 2 || got[0] != "img-1\tUbuntu, 24.04" {
		t.Errorf("%q", got)
	}
	p.on("GET /api/v1/platform/infra/catalog/regions", ok(`[{"code":"r1","availability_zones":[{"id":"az-1","code":"r1a"}]},{"code":"r2","availability_zones":[{"id":"az-2","code":"r2a"}]}]`))
	if got := values(u.tab("networking", "create-subnet", "--region", "r2", "--availability-zone-id", "")); !slices.Equal(got, []string{"az-2"}) {
		t.Errorf("zones of the region: %v", got)
	}
	p.on("GET /api/v1/vpc/securitygroups/g-1/rules", ok(`{"revision":3,"rules":[{"id":"rule-1","direction":"inbound","protocol":"tcp","port_from":22}]}`))
	if got := u.tab("firewall", "delete-security-group-rule", "--security-group-id", "g-1", "--rule-id", ""); len(got) != 1 || got[0] != "rule-1\tinbound, tcp, 22" {
		t.Errorf("%q", got)
	}
	contains(t, strings.Join(u.tab("firewall", "delete-security-group-rule", "--rule-id", ""), "\n"), "Give --security-group-id first")

	// The accounts of the person, whatever account is in use.
	p.on("GET /api/v1/org/accounts/me", ok(`[{"id":"acc-1","name":"Main"}]`))
	if got := u.tab("compute", "list-vms", "--account-id", ""); len(got) != 1 || !strings.HasPrefix(got[0], "acc-1") {
		t.Errorf("%q", got)
	}
	for _, r := range p.got {
		if r.Method != "GET" {
			t.Errorf("tab sent %s %s", r.Method, r.Path)
		}
	}
}

func TestTabNeverFails(t *testing.T) {
	p := newPlatform(t)
	u := p.user(t)
	const vms = "GET /api/v1/compute/instances?limit=100&page=1"
	for _, c := range []struct {
		a    answer
		want string
	}{
		{answer{403, `{}`}, "may not list"},
		{answer{500, `{}`}, "could not be loaded"},
		{answer{200, `not json`}, "could not be loaded"},
		{ok(`[]`), "Nothing to suggest"},
	} {
		p.on(vms, c.a)
		contains(t, strings.Join(u.tab("compute", "get-vm", "--instance-id", ""), "\n"), c.want)
	}
	// A plain text input offers nothing, not the files in this folder.
	r := u.want(ExitOK, "__complete", "compute", "create-vm", "--name", "")
	if strings.TrimSpace(r.out) != ":4" {
		t.Errorf("%q", r.out)
	}
}

// Some lists come wrapped in an object. Tables, --all and tab all need the
// rows; JSON stays what the API sent.
func TestWrappedLists(t *testing.T) {
	p := newPlatform(t)
	u := p.user(t)
	p.on("GET /api/v1/quotas/quotas", ok(`{"quotas":[{"code":"compute.vm","name":"VMs","limit":25}]}`))
	if got := u.tab("account", "request-quota-increase", "--quota-code", ""); len(got) != 1 || got[0] != "compute.vm\tVMs, 25" {
		t.Errorf("%q", got)
	}
	if r := u.want(ExitOK, "account", "list-quotas"); !strings.Contains(r.out, "compute.vm") || strings.Contains(r.out, "{") {
		t.Errorf("not a table: %s", r.out)
	}
	if r := u.want(ExitOK, "account", "list-quotas", "--query", "quotas[0].limit"); r.out != "25\n" {
		t.Errorf("%q", r.out)
	}
	contains(t, u.want(ExitOK, "account", "list-quotas", "-o", "json").out, `"quotas"`)
}

func TestTabReadsOnlyTheStartOfAHugeList(t *testing.T) {
	p := newPlatform(t)
	p.on("GET /api/v1/compute/operations?limit=100", answer{200, `{"data":[{"id":"op-1","kind":"vm.start"}],"meta":{"page":1,"pages":102,"total":10125}}`})
	if got := values(p.user(t).tab("compute", "get-operation", "--id", "")); !slices.Equal(got, []string{"op-1"}) {
		t.Errorf("%v", got)
	}
	if len(p.got) != 1 {
		t.Errorf("%d requests for one tab press", len(p.got))
	}
}
