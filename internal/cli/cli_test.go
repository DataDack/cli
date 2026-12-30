package cli

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	key = "sk_0123456789abcdef0123456789abcdef"
	acc = "acc-1"
)

var token = "h." + base64.RawURLEncoding.EncodeToString([]byte(`{"account_id":"`+acc+`"}`)) + ".sig"

type request struct {
	Method, Path, Body string
	Header             http.Header
}

// platform is a fake API. Routes answer in order; the last answer repeats.
type platform struct {
	*httptest.Server
	mu     sync.Mutex
	got    []request
	routes map[string][]answer
	token  string
}

type answer struct {
	status int
	body   string
}

func ok(data string) answer { return answer{200, `{"data":` + data + `,"meta":{}}`} }

func newPlatform(t *testing.T) *platform {
	t.Helper()
	p := &platform{routes: map[string][]answer{}, token: token}
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		p.mu.Lock()
		defer p.mu.Unlock()
		if r.URL.Path == "/api/v1/auth/keys/token" {
			var in map[string]string
			_ = json.Unmarshal(body, &in)
			if in["access_key_id"] != key[:10] || in["secret_access_key"] != key || r.Header.Get("Authorization") != "" {
				w.WriteHeader(401)
				_, _ = io.WriteString(w, `{"meta":{"message":"invalid access key"}}`)
				return
			}
			_, _ = fmt.Fprintf(w, `{"data":{"access_token":%q,"token_type":"Bearer","expires_in":900}}`, p.token)
			return
		}
		p.got = append(p.got, request{r.Method, r.URL.RequestURI(), string(body), r.Header})
		if r.Header.Get("Authorization") != "Bearer "+p.token {
			w.WriteHeader(401)
			return
		}
		k := r.Method + " " + r.URL.RequestURI()
		list := p.routes[k]
		if len(list) == 0 {
			w.WriteHeader(404)
			_, _ = io.WriteString(w, `{"meta":{"message":"no such thing","code":"NotFound"}}`)
			return
		}
		if len(list) > 1 {
			p.routes[k] = list[1:]
		}
		w.WriteHeader(list[0].status)
		_, _ = io.WriteString(w, list[0].body)
	}))
	t.Cleanup(p.Close)
	return p
}

// on takes the lock because a request the CLI gave up on may still be running.
func (p *platform) on(route string, a ...answer) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.routes[route] = a
}

type result struct {
	code     int
	out, err string
}

// person runs commands against a platform, by default from CI: a key in the
// environment and no terminal.
type person struct {
	t           *testing.T
	env         map[string]string
	in          string
	hidden      string
	interactive bool
}

func (p *platform) user(t *testing.T) *person {
	return &person{t: t, env: map[string]string{
		"DATADACK_CONFIG_DIR": filepath.Join(t.TempDir(), "cfg"), "DATADACK_ENDPOINT": p.URL, "DATADACK_ACCESS_KEY": key,
	}}
}

func (u *person) run(args ...string) result {
	u.t.Helper()
	var out, errs bytes.Buffer
	a := &App{
		Version: "9.9.9", In: strings.NewReader(u.in), Out: &out, Err: &errs, Interactive: u.interactive,
		Getenv:     func(k string) string { return u.env[k] },
		ReadHidden: func() (string, error) { return u.hidden, nil },
		Sleep:      func(ctx context.Context, _ time.Duration) error { return ctx.Err() },
	}
	code := a.Run(context.Background(), args)
	r := result{code, out.String(), errs.String()}
	for _, secret := range []string{key, token} {
		if strings.Contains(r.out+r.err, secret) {
			u.t.Errorf("%v printed a secret:\n%s%s", args, r.out, r.err)
		}
	}
	return r
}

func (u *person) want(code int, args ...string) result {
	u.t.Helper()
	r := u.run(args...)
	if r.code != code {
		u.t.Fatalf("%v: exit %d, want %d\nstdout: %s\nstderr: %s", args, r.code, code, r.out, r.err)
	}
	return r
}

func contains(t *testing.T, s string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(s, p) {
			t.Errorf("missing %q in:\n%s", p, s)
		}
	}
}

func TestReadCommand(t *testing.T) {
	p := newPlatform(t)
	p.on("GET /api/v1/compute/instances?limit=100&page=1", ok(`[{"id":"i-1","name":"web","status":"running"}]`))
	r := p.user(t).want(ExitOK, "compute", "list-vms")
	if r.out != "ID   NAME  STATUS\ni-1  web   running\n" || r.err != "" {
		t.Errorf("%q %q", r.out, r.err)
	}
	h := p.got[0].Header
	if h.Get("X-Account-Id") != acc || h.Get("User-Agent") != "datadack-cli/9.9.9" || h.Get("Idempotency-Key") != "" {
		t.Errorf("headers: %v", h)
	}
	r = p.user(t).want(ExitOK, "compute", "list-vms", "-o", "json", "--query", "[0].id")
	if r.out != "\"i-1\"\n" {
		t.Errorf("%q", r.out)
	}
}

func TestExitCodes(t *testing.T) {
	p := newPlatform(t)
	for status, code := range map[int]int{400: ExitError, 403: ExitForbidden, 404: ExitNotFound, 409: ExitConflict, 429: ExitUnavailable, 503: ExitUnavailable} {
		p.on("GET /api/v1/compute/instances/x", answer{status, `{"meta":{"message":"why","code":"C","traceId":"tr-9"}}`})
		r := p.user(t).want(code, "compute", "get-vm", "--instance-id", "x")
		contains(t, r.err, "why", "tr-9")
		if r.out != "" {
			t.Errorf("%d: an error went to stdout: %s", status, r.out)
		}
	}
	u := p.user(t)
	u.want(ExitUsage, "compute", "get-vm")
	u.want(ExitUsage, "compute", "get-vm", "--nope")
	u.want(ExitUsage, "compute", "get-vm", "x")
	u.want(ExitUsage, "nope")
	contains(t, u.want(ExitUsage, "compute", "list-vm").err, "list-vms")
	u.want(ExitUsage, "compute", "vm-power", "--instance-id", "x", "--action", "explode")
	u.want(ExitUsage, "compute", "list-vms", "-o", "xml")
	u.want(ExitUsage, "--endpoint", "http://example.com", "compute", "list-vms")
	u.env["DATADACK_ACCESS_KEY"] = ""
	contains(t, u.want(ExitAuth, "compute", "list-vms").err, "ddc login")
	u.env["DATADACK_ACCESS_KEY"] = "sk_ffffffffffffffffffffffffffffffff"
	u.want(ExitAuth, "compute", "list-vms")
	p.Close()
	u.env["DATADACK_ACCESS_KEY"] = key
	u.want(ExitUnavailable, "compute", "list-vms")
}

func TestPagination(t *testing.T) {
	p := newPlatform(t)
	page := func(n int) answer {
		return answer{200, fmt.Sprintf(`{"data":[{"id":"i-%d"}],"meta":{"page":%d,"pages":3,"total":3}}`, n, n)}
	}
	for n := 1; n <= 3; n++ {
		p.on(fmt.Sprintf("GET /api/v1/compute/instances?limit=100&page=%d", n), page(n))
	}
	u := p.user(t)
	contains(t, u.want(ExitOK, "compute", "list-vms").err, "page 1 of 3 (3 in total)", "--all")
	if r := u.want(ExitOK, "compute", "list-vms", "--all"); r.out != "ID\ni-1\ni-2\ni-3\n" || r.err != "" {
		t.Errorf("%q %q", r.out, r.err)
	}
	// An API that ignores page must not be read for ever.
	p.on("GET /api/v1/compute/instances?limit=100&page=2", page(1))
	u.want(ExitError, "compute", "list-vms", "--all")
}

func TestCursorPagination(t *testing.T) {
	p := newPlatform(t)
	first := "GET /api/v1/tags/resources?tag%3Aenv=prod"
	p.on(first, answer{200, `{"data":[{"id":"a"}],"meta":{"nextCursor":"n1"}}`})
	p.on("GET /api/v1/tags/resources?cursor=n1&tag%3Aenv=prod", answer{200, `{"data":[{"id":"b"}],"meta":{}}`})
	r := p.user(t).want(ExitOK, "account", "find-resources-by-tag", "--tag-key", "env", "--tag-values", "prod", "--all", "--query", "[].id")
	if r.out != "a\nb\n" {
		t.Errorf("%q\n%v", r.out, p.got)
	}
}

func TestDestructiveNeedsTheTypedID(t *testing.T) {
	p := newPlatform(t)
	p.on("DELETE /api/v1/compute/instances/i-1", ok(`{"id":"i-1"}`))
	u := p.user(t)
	u.want(ExitConfirm, "compute", "delete-vm", "--instance-id", "i-1")
	u.interactive = true
	for _, wrong := range []string{"y\n", "yes\n", "\n", ""} {
		u.in = wrong
		u.want(ExitConfirm, "compute", "delete-vm", "--instance-id", "i-1")
	}
	if len(p.got) != 0 {
		t.Fatalf("sent %v without confirmation", p.got)
	}
	u.in = "i-1\n"
	contains(t, u.want(ExitOK, "compute", "delete-vm", "--instance-id", "i-1").err, "cannot be undone", acc)
	u.interactive, u.in = false, ""
	u.want(ExitOK, "compute", "delete-vm", "--instance-id", "i-1", "--yes")
	if len(p.got) != 2 {
		t.Errorf("%d requests", len(p.got))
	}
}

var createVM = []string{"compute", "create-vm", "--name", "web", "--region", "r", "--machine-type-id", "m", "--image-id", "im",
	"--billing-cycle", "monthly", "--security-group-ids", "a", "--security-group-ids", "b", "--disk-size-gb", "30"}

func TestPaidCommandShowsThePriceAndAsks(t *testing.T) {
	p := newPlatform(t)
	p.on("GET /api/v1/compute/instances/estimate?billing_cycle=monthly&machine_type_id=m",
		ok(`{"cycle":"monthly","base":1000,"gst":180,"total":1180,"due_now":342.58}`))
	p.on("POST /api/v1/compute/instances", ok(`{"id":"i-1","status":"pending"}`))
	u := p.user(t)
	u.want(ExitConfirm, createVM...)
	u.interactive, u.in = true, "n\n"
	contains(t, u.want(ExitConfirm, createVM...).err, "₹1,000.00 + GST ₹180.00 = ₹1,180.00", "₹342.58")
	u.in = "y\n"
	u.want(ExitOK, createVM...)
	last := p.got[len(p.got)-1]
	want := `{"billing_cycle":"monthly","disk_size_gb":30,"image_id":"im","machine_type_id":"m","name":"web","region":"r","security_group_ids":["a","b"]}`
	if last.Method != "POST" || last.Body != want {
		t.Errorf("%s %s", last.Method, last.Body)
	}
	if !strings.HasPrefix(last.Header.Get("Idempotency-Key"), "cli-") {
		t.Error("no idempotency key")
	}
}

func TestUnknownOutcomeIsSaid(t *testing.T) {
	p := newPlatform(t)
	p.on("DELETE /api/v1/vpc/networks/v", answer{502, `{}`})
	contains(t, p.user(t).want(ExitUnavailable, "networking", "delete-vpc", "--id", "v", "--yes").err, "not known", "Check the resource")
	if len(p.got) != 1 {
		t.Errorf("a delete was sent %d times", len(p.got))
	}

	// The server makes one VM however often it is asked with the same key.
	p.got = nil
	p.on("POST /api/v1/compute/instances", answer{502, `{}`})
	r := p.user(t).want(ExitUnavailable, append(append([]string{}, createVM...), "--yes")...)
	if len(p.got) != 4 {
		t.Fatalf("a VM create is safe to repeat; sent %d times", len(p.got))
	}
	sent := p.got[0].Header.Get("Idempotency-Key")
	contains(t, r.err, "--idempotency-key "+sent)
	for _, g := range p.got {
		if sent == "" || g.Header.Get("Idempotency-Key") != sent {
			t.Errorf("the key changed between attempts: %q, %q", sent, g.Header.Get("Idempotency-Key"))
		}
	}
}

func TestSecretsComeFromStdinOrAPrompt(t *testing.T) {
	p := newPlatform(t)
	p.on("POST /api/v1/compute/instances/i-1/password", answer{400, `{"meta":{"message":"weak: Hunter2222"}}`})
	u := p.user(t)
	args := []string{"compute", "reset-vm-password", "--id", "i-1"}
	u.want(ExitUsage, append(args, "--password", "Hunter2222")...)
	contains(t, u.want(ExitUsage, args...).err, "--password-stdin")
	u.in = "Hunter2222\n"
	r := u.want(ExitError, append(args, "--password-stdin")...)
	if strings.Contains(r.err, "Hunter2222") || p.got[0].Body != `{"password":"Hunter2222"}` {
		t.Errorf("%s / %s", r.err, p.got[0].Body)
	}
	u.in, u.interactive, u.hidden = "", true, "Typed1234"
	u.want(ExitError, args...)
	if p.got[1].Body != `{"password":"Typed1234"}` {
		t.Errorf("%s", p.got[1].Body)
	}
}

func TestInputFile(t *testing.T) {
	p := newPlatform(t)
	p.on("POST /api/v1/vpc/networks", ok(`{"id":"v"}`))
	u := p.user(t)
	u.in = `{"name":"a","region":"r","cidr":"10.0.0.0/16","subnets":[{"x":1}]}`
	u.want(ExitOK, "networking", "create-vpc", "--input", "-", "--name", "b")
	if got := p.got[0].Body; got != `{"cidr":"10.0.0.0/16","name":"b","region":"r","subnets":[{"x":1}]}` {
		t.Errorf("%s", got)
	}
	u.in = `{"nmae":"a"}`
	contains(t, u.want(ExitUsage, "networking", "create-vpc", "--input", "-").err, "nmae")
}

func TestWait(t *testing.T) {
	const op = "GET /api/v1/compute/operations/op-1"
	p := newPlatform(t)
	p.on("POST /api/v1/compute/instances", ok(`{"id":"i-1","status":"pending","operation_id":"op-1"}`))
	p.on(op, ok(`{"state":"running","phase":"boot"}`), ok(`{"state":"succeeded"}`))
	p.on("GET /api/v1/compute/instances/i-1", ok(`{"id":"i-1","status":"starting"}`), ok(`{"id":"i-1","status":"running"}`))
	u := p.user(t)
	args := append(append([]string{}, createVM...), "--yes", "--wait", "--query", "status")
	if r := u.want(ExitOK, args...); r.out != "running\n" {
		t.Errorf("%q %s", r.out, r.err)
	}
	p.on(op, ok(`{"state":"failed","error":"no space"}`))
	r := u.want(ExitWait, append(append([]string{}, createVM...), "--yes", "--wait", "--query", "id")...)
	contains(t, r.err, "no space")
	if r.out != "i-1\n" {
		t.Errorf("the new id must still be printed: %q", r.out)
	}
	p.on(op, ok(`{"state":"running"}`))
	contains(t, u.want(ExitWait, append(args, "--wait-timeout", "50ms")...).err, "--wait-timeout")

	// stopped is where a start begins as well as where a stop ends.
	p.on("POST /api/v1/compute/instances/i-1/actions/start", ok(`{}`))
	p.on("GET /api/v1/compute/instances/i-1", ok(`{"status":"stopped"}`), ok(`{"status":"running"}`))
	if r := u.want(ExitOK, "compute", "vm-power", "--instance-id", "i-1", "--action", "start", "--wait", "--query", "status"); r.out != "running\n" {
		t.Errorf("%q", r.out)
	}
	p.on("DELETE /api/v1/vpc/networks/v", ok(`{}`))
	p.on("GET /api/v1/vpc/networks/v", ok(`{"status":"deleting"}`), answer{404, `{}`})
	u.want(ExitOK, "networking", "delete-vpc", "--id", "v", "--yes", "--wait")
}

func TestToken(t *testing.T) {
	p := newPlatform(t)
	u := p.user(t)
	u.env["DATADACK_ACCESS_KEY"], u.env["DATADACK_ENDPOINT"] = "", ""
	u.want(ExitAuth, "token", "--profile", "work")
	u.in = key + "\n"
	u.want(ExitOK, "login", "--key", "--profile", "work", "--endpoint", p.URL, "--credential-store", "file")
	// The helper that fails on a printed secret is left out: this command's
	// job is to print the token.
	var out, errs bytes.Buffer
	a := &App{Version: "9.9.9", In: strings.NewReader(""), Out: &out, Err: &errs, Getenv: func(k string) string { return u.env[k] }}
	if code := a.Run(context.Background(), []string{"token", "--profile", "work", "--output", "json"}); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errs.String())
	}
	contains(t, out.String(), `"access_token": "`+token+`"`, `"account_id": "acc-1"`, `"endpoint": "`+p.URL+`"`, `"expires_at": "20`)
	if strings.Contains(out.String(), key) || strings.Contains(errs.String(), token) {
		t.Errorf("a secret is where it should not be:\n%s%s", out.String(), errs.String())
	}
}

func TestLoginAsksForIDAndSecret(t *testing.T) {
	p := newPlatform(t)
	u := p.user(t)
	u.env["DATADACK_ACCESS_KEY"], u.env["DATADACK_ENDPOINT"] = "", ""
	u.interactive = true
	login := []string{"login", "--key", "--endpoint", p.URL, "--credential-store", "file"}
	for _, c := range []struct {
		id, secret string
		code       int
		says       string
	}{
		{"AKIA123", key, ExitUsage, "not an access key ID"},
		{key[:10], key[:10], ExitUsage, "that is the key's ID"},
		{"sk_fffffff", key, ExitUsage, "belongs to the key " + key[:10]},
		{key[:10], key, ExitOK, "Signed in"},
		{key, "", ExitOK, "Signed in"},
	} {
		u.in, u.hidden = c.id+"\n", c.secret
		contains(t, u.want(c.code, login...).err, "Access key ID:", c.says)
	}
}

func TestLoginSaveUseLogout(t *testing.T) {
	p := newPlatform(t)
	p.on("GET /api/v1/compute/instances?limit=100&page=1", ok(`[]`))
	u := p.user(t)
	u.env["DATADACK_ACCESS_KEY"], u.env["DATADACK_ENDPOINT"] = "", ""
	u.want(ExitUsage, "login")
	u.in = "not a key"
	u.want(ExitUsage, "login", "--key", "--endpoint", p.URL)
	u.in = "sk_ffffffffffffffffffffffffffffffff"
	u.want(ExitAuth, "login", "--key", "--endpoint", p.URL)
	dir := u.env["DATADACK_CONFIG_DIR"]
	if _, err := os.Stat(dir); err == nil {
		t.Error("a refused key left files behind")
	}
	u.in = key + "\n"
	r := u.want(ExitOK, "login", "--key", "--endpoint", p.URL, "--credential-store", "file")
	contains(t, r.err, "sk_0123456", acc)
	u.in = ""
	contains(t, u.want(ExitOK, "compute", "list-vms").err, "Nothing found")
	contains(t, u.want(ExitOK, "whoami", "-o", "json").out, `"account_id": "acc-1"`)
	raw, _ := os.ReadFile(filepath.Join(dir, "config.json"))
	if strings.Contains(string(raw), key) {
		t.Error("the key is in config.json")
	}
	// Another address must not be handed this key.
	other := newPlatform(t)
	u.want(ExitAuth, "compute", "list-vms", "--endpoint", other.URL)
	if len(other.got) != 0 {
		t.Error("the other host was called")
	}
	u.want(ExitOK, "logout")
	u.want(ExitAuth, "compute", "list-vms")
	if left, _ := os.ReadDir(filepath.Join(dir, "credentials")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestKeyFromTheEnvironmentLeavesNothingOnDisk(t *testing.T) {
	p := newPlatform(t)
	p.on("GET /api/v1/compute/instances?limit=100&page=1", ok(`[]`))
	u := p.user(t)
	u.want(ExitOK, "compute", "list-vms")
	if _, err := os.Stat(u.env["DATADACK_CONFIG_DIR"]); err == nil {
		t.Error("files were written")
	}
}

func TestAccountChoice(t *testing.T) {
	p := newPlatform(t)
	p.token = "opaque-unbound-token"
	p.on("GET /api/v1/org/accounts/me", ok(`[{"id":"a1","name":"One"},{"id":"a2","name":"Two"}]`))
	p.on("GET /api/v1/compute/instances?limit=100&page=1", ok(`[]`))
	p.on("GET /api/v1/billing/ledger/a2/balance", ok(`{"balance":1234.5}`))
	u := p.user(t)
	contains(t, u.want(ExitUsage, "compute", "list-vms").err, "a1  One", "a2  Two")
	r := u.want(ExitOK, "billing", "get-ledger-balance", "--account-id", "a2")
	contains(t, r.out, "₹1,234.50")
	u.env["DATADACK_ACCOUNT_ID"] = "a1"
	u.want(ExitOK, "compute", "list-vms")
	if got := p.got[len(p.got)-1].Header.Get("X-Account-Id"); got != "a1" {
		t.Errorf("account %q", got)
	}
}

// Some lists say how to go on in the answer itself.
func TestPagesInTheAnswer(t *testing.T) {
	for _, c := range []struct {
		name  string
		pages []string // route, answer, route, answer
		args  []string
	}{
		{"a token", []string{
			"GET /v2/apis", `{"items":[{"apiId":"a"}],"nextToken":"t1"}`,
			"GET /v2/apis?nextToken=t1", `{"items":[{"apiId":"b"}]}`,
		}, []string{"api-gateway", "list-http-apis", "--query", "[].apiId"}},
		{"a page number", []string{
			"GET /v1/workflows/agents", `{"data":{"items":[{"id":"a"}],"page":1,"page_size":1,"total":2}}`,
			"GET /v1/workflows/agents?p=2", `{"data":{"items":[{"id":"b"}],"page":2,"page_size":1,"total":2}}`,
		}, []string{"automations", "list-agents", "--query", "[].id"}},
		{"rows to skip", []string{
			"GET /api/v1/integrations/triggers", `{"data":{"items":[{"id":"a"}],"total":2}}`,
			"GET /api/v1/integrations/triggers?offset=1", `{"data":{"items":[{"id":"b"}],"total":2}}`,
		}, []string{"integrations", "list-integration-triggers", "--query", "[].id"}},
		{"two values", []string{
			"GET /api/v1/cloudtrail", `{"data":{"events":[{"id":"a"}],"next_before_ts":"2026-12-30T00:00:00Z","next_before_id":"a"}}`,
			"GET /api/v1/cloudtrail?before_id=a&before_ts=2026-12-30T00%3A00%3A00Z", `{"data":{"events":[{"id":"b"}]}}`,
		}, []string{"monitoring", "list-cloudtrail-events", "--query", "[].id"}},
	} {
		p := newPlatform(t)
		for i := 0; i < len(c.pages); i += 2 {
			p.on(c.pages[i], answer{200, c.pages[i+1]})
		}
		u := p.user(t)
		if r := u.want(ExitOK, append(c.args, "--all")...); r.out != "a\nb\n" {
			t.Errorf("%s: %q %s\n%v", c.name, r.out, r.err, p.got)
		}
		contains(t, u.want(ExitOK, c.args[:2]...).err, "--all")
	}
}

func TestWaitFindsTheResource(t *testing.T) {
	p := newPlatform(t)
	u := p.user(t)
	// Read by its name, not by its id.
	p.on("POST /v1/functions", ok(`{"id":"uuid","name":"hello"}`))
	p.on("GET /v1/functions/hello", ok(`{"name":"hello","state":"Pending"}`), ok(`{"name":"hello","state":"Active"}`))
	if r := u.want(ExitOK, "serverless", "deploy-function-package", "--function-name", "hello", "--image", "x", "--yes", "--wait", "--query", "state"); r.out != "Active\n" {
		t.Errorf("%q %s", r.out, r.err)
	}
	// Deleting a part leaves the resource there.
	p.on("DELETE /api/v1/domains/registry/a.example.com/redirect", ok(`{}`))
	p.on("GET /api/v1/domains/registry/a.example.com", ok(`{"status":"active"}`))
	u.want(ExitOK, "domains", "clear-hostname-redirect", "--hostname", "a.example.com", "--yes", "--wait")
	// A password that only this answer has is not lost.
	p.on("POST /api/v1/hosting/accounts/h/password", ok(`{"password":"made-for-you"}`))
	defer func() { // the key the server wants in the body is made for the person
		if !slices.ContainsFunc(p.got, func(r request) bool {
			return strings.HasSuffix(r.Path, "/password") && strings.Contains(r.Body, `"idempotency_key":"`)
		}) {
			t.Errorf("no key was sent: %v", p.got)
		}
	}()
	p.on("GET /api/v1/hosting/accounts/h", ok(`{"id":"h","status":"PENDING"}`), ok(`{"id":"h","status":"ACTIVE"}`))
	if r := u.want(ExitOK, "hosting", "change-hosting-password", "--id", "h", "--yes", "--wait", "--output", "json"); !strings.Contains(r.out, "ACTIVE") || !strings.Contains(r.out, "made-for-you") {
		t.Errorf("%q %s", r.out, r.err)
	}
}
