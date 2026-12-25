package cli

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/DataDack/ddack-cli/internal/catalog"
)

const (
	vmList  = "GET /api/v1/compute/instances?limit=100&page=1"
	vmPage2 = "GET /api/v1/compute/instances?limit=100&page=2"
	uuid17  = "01a0de5c-afc0-7fbb-abd1-99d4c85e9eac"
	uuid18  = "01a0f6eb-a0c6-7645-bfac-dc80d8c213c0"
)

func numbered(t *testing.T) (*platform, *person) {
	p := newPlatform(t)
	p.on(vmList, answer{200, `{"data":[{"id":"` + uuid17 + `","typed_id":"i-06","tenant_serial":17,"name":"web"}],"meta":{"page":1,"pages":2}}`})
	p.on(vmPage2, answer{200, `{"data":[{"id":"` + uuid18 + `","tenant_serial":18,"name":"db"},{"id":"x-0","tenant_serial":0,"name":"none"}],"meta":{"page":2,"pages":2}}`})
	return p, p.user(t)
}

func TestTablesShowTheConsolesIDs(t *testing.T) {
	p, u := numbered(t)
	if got := u.want(ExitOK, "compute", "list-vms", "--all").out; got != "ID     NAME\nVM-17  web\nVM-18  db\nx-0    none\n" {
		t.Errorf("%q", got)
	}
	contains(t, u.want(ExitOK, "compute", "list-vms", "--columns", "id,uuid").out, "VM-17  "+uuid17)
	for _, format := range []string{"json", "yaml", "text"} {
		if got := u.want(ExitOK, "compute", "list-vms", "-o", format).out; !strings.Contains(got, uuid17) || strings.Contains(got, "VM-17") {
			t.Errorf("%s is not what the API sent: %s", format, got)
		}
	}
	if got := u.want(ExitOK, "compute", "list-vms", "--query", "[0].id").out; strings.TrimSpace(got) != uuid17 {
		t.Errorf("--query: %q", got)
	}
	// One VM, asked for by its number, which is on the second page.
	p.on("GET /api/v1/compute/instances/"+uuid18, ok(`{"id":"`+uuid18+`","tenant_serial":18,"typed_id":"i-07","name":"db"}`))
	if got := u.want(ExitOK, "compute", "get-vm", "--instance-id", "vm-18").out; got != "id    VM-18\nuuid  "+uuid18+"\nname  db\n" {
		t.Errorf("%q", got)
	}
}

func TestANumberIsConfirmedAsTypedAndSentAsTheUUID(t *testing.T) {
	p, u := numbered(t)
	u.interactive, u.in = true, "VM-17\n"
	p.on("DELETE /api/v1/compute/instances/"+uuid17, ok(`null`))
	r := u.want(ExitOK, "compute", "delete-vm", "--instance-id", "VM-17")
	contains(t, r.err, "Type VM-17 to confirm")
	if last := p.got[len(p.got)-1]; last.Method != "DELETE" || !strings.HasSuffix(last.Path, uuid17) {
		t.Errorf("sent %s %s", last.Method, last.Path)
	}
}

func TestANumberThatNamesNothingSendsNothing(t *testing.T) {
	p, u := numbered(t)
	for _, c := range []struct {
		id   string
		code int
		say  string
	}{
		{"VM-19", ExitNotFound, "there is no VM-19 in this account"},
		{"VM-1", ExitNotFound, "there is no VM-1 in this account"},
		{"SG-17", ExitUsage, "--instance-id takes an id such as VM-17, not SG-17"},
	} {
		contains(t, u.want(c.code, "compute", "delete-vm", "--yes", "--instance-id", c.id).err, c.say)
	}
	p.on(vmPage2, answer{403, `{}`}) // half a list proves nothing
	contains(t, u.want(ExitForbidden, "compute", "delete-vm", "--yes", "--instance-id", "VM-18").err, "VM-18 could not be looked up")
	for _, r := range p.got {
		if r.Method != "GET" {
			t.Errorf("sent %s %s", r.Method, r.Path)
		}
	}
}

func TestOnlyIDsAreLookedUp(t *testing.T) {
	p, u := numbered(t)
	p.on("PATCH /api/v1/compute/instances/"+uuid17, ok(`null`))
	u.run("compute", "update-vm", "--instance-id", "VM-17", "--name", "VM-18")
	last := p.got[len(p.got)-1]
	contains(t, last.Body, `"name":"VM-18"`)

	l := (&App{}).lookup(t.Context())
	got, err := l.value("tags", "", "", map[string]any{"owner_id": "VM-17"})
	if m, _ := got.(map[string]any); err != nil || m["owner_id"] != "VM-17" {
		t.Errorf("a tag was changed: %v %v", got, err)
	}
	vm, _ := catalog.SplitSerial("VM-17")
	l.lists[vm] = []map[string]any{{"id": uuid17, "tenant_serial": json.Number("17")}}
	got, err = l.value("rules", "", "", []any{map[string]any{"target_id": "VM-17", "note": "VM-17"}})
	m := got.([]any)[0].(map[string]any)
	if err != nil || m["target_id"] != uuid17 || m["note"] != "VM-17" {
		t.Errorf("%v %v", got, err)
	}
}

func TestTabOffersNumbers(t *testing.T) {
	p, u := numbered(t)
	if got := values(u.tab("compute", "get-vm", "--instance-id", "")); !slices.Contains(got, "VM-17") || slices.Contains(got, uuid17) {
		t.Errorf("%v", got)
	}
	if got := values(u.tab("compute", "get-vm", "--instance-id", "01a0de")); !slices.Contains(got, uuid17) {
		t.Errorf("the start of a UUID: %v", got)
	}
	p.on("GET /api/v1/vpc/networks?limit=100&page=1", ok(`[{"id":"v-uuid","tenant_serial":3}]`))
	p.on("GET /api/v1/vpc/subnets?limit=100&page=1&vpc_id=v-uuid", ok(`[{"id":"s-uuid","tenant_serial":9,"name":"a"}]`))
	if got := values(u.tab("compute", "create-vm", "--vpc-id", "VPC-3", "--subnet-id", "")); !slices.Equal(got, []string{"SUBNET-9"}) {
		t.Errorf("after a VPC given by number: %v", got)
	}
}
