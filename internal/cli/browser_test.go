package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// console is a fake of the platform's OAuth server with its strict rule: a
// refresh token used twice ends the sign-in.
type console struct {
	*httptest.Server
	mu        sync.Mutex
	challenge string
	redirect  string
	n         int
	live      map[string]string // refresh token -> sign-in id
	used      map[string]string
	ended     map[string]bool
	ttl       int
	renewals  int
	waits     int // times a waiting CLI hears "not yet", every other one as an outage
	declined  bool
}

const goodCode = "ddmcpa_0123456789abcdef0123456789abcdef"

func newConsole(t *testing.T) *console {
	t.Helper()
	p := &console{live: map[string]string{}, used: map[string]string{}, ended: map[string]bool{}, ttl: 900}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /oauth/authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		p.mu.Lock()
		p.challenge, p.redirect = q.Get("code_challenge"), q.Get("redirect_uri")
		p.mu.Unlock()
		if q.Get("client_id") != "datadack-cli" || q.Get("code_challenge_method") != "S256" || q.Get("device") == "" {
			t.Errorf("authorize: %v", q)
		}
	})
	mux.HandleFunc("POST /oauth/token", p.tokens)
	mux.HandleFunc("POST /oauth/revoke", func(_ http.ResponseWriter, r *http.Request) {
		var in map[string]string
		_ = json.NewDecoder(r.Body).Decode(&in)
		p.mu.Lock()
		defer p.mu.Unlock()
		p.ended[p.live[in["token"]]] = true
	})
	mux.HandleFunc("GET /connect/cli", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("GET /api/v1/compute/instances", func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer h.") || r.Header.Get("X-Account-Id") != acc {
			w.WriteHeader(401)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"vm-1","name":"web"}],"meta":{}}`))
	})
	p.Server = httptest.NewServer(mux)
	t.Cleanup(p.Close)
	return p
}

func (p *console) tokens(w http.ResponseWriter, r *http.Request) {
	var in map[string]string
	_ = json.NewDecoder(r.Body).Decode(&in)
	p.mu.Lock()
	defer p.mu.Unlock()
	refuse := func(why string) {
		w.WriteHeader(400)
		_, _ = fmt.Fprintf(w, `{"error":"invalid_grant","error_description":%q}`, why)
	}
	id := ""
	if in["grant_type"] == "urn:datadack:params:oauth:grant-type:cli-wait" {
		sum := sha256.Sum256([]byte(in["code_verifier"]))
		switch {
		case base64.RawURLEncoding.EncodeToString(sum[:]) != p.challenge:
			refuse("unknown sign-in")
			return
		case p.waits > 0:
			if p.waits--; p.waits%2 == 0 {
				w.WriteHeader(400)
				_, _ = w.Write([]byte(`{"error":"authorization_pending"}`))
			} else {
				w.WriteHeader(503)
			}
			return
		case p.declined:
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"error":"access_denied"}`))
			return
		}
		p.n++
		id = fmt.Sprintf("grant-%d", p.n)
	} else if in["grant_type"] == "authorization_code" {
		sum := sha256.Sum256([]byte(in["code_verifier"]))
		if in["code"] != goodCode || in["redirect_uri"] != p.redirect || base64.RawURLEncoding.EncodeToString(sum[:]) != p.challenge {
			refuse("code_verifier does not match")
			return
		}
		p.n++
		id = fmt.Sprintf("grant-%d", p.n)
	} else {
		if old := p.used[in["refresh_token"]]; old != "" {
			p.ended[old] = true
			refuse("refresh token already used; sign in again")
			return
		}
		if id = p.live[in["refresh_token"]]; id == "" || p.ended[id] {
			refuse("access was revoked; sign in again")
			return
		}
		p.used[in["refresh_token"]] = id
		p.renewals++
	}
	p.n++
	refresh := fmt.Sprintf("ddmcpr_refresh-secret-%d", p.n)
	p.live[refresh] = id
	body := base64.RawURLEncoding.EncodeToString(fmt.Appendf(nil, `{"account_id":%q,"cred_id":%q,"email":"riya@acme.example","n":%d}`, acc, id, p.n))
	_, _ = fmt.Fprintf(w, `{"access_token":"h.%s.s","token_type":"Bearer","expires_in":%d,"refresh_token":%q,"account_id":%q,"account_name":"Acme","email":"riya@acme.example","session_expires_at":%q}`,
		body, p.ttl, refresh, acc, time.Now().Add(720*time.Hour).Format(time.RFC3339))
}

// someone is a person at a terminal. visit is their browser.
type someone struct {
	*person
	visit func(page string) error
}

func (p *console) person(t *testing.T) *someone {
	return &someone{person: &person{t: t, interactive: true, env: map[string]string{
		"DATADACK_CONFIG_DIR": filepath.Join(t.TempDir(), "cfg"), "DATADACK_ENDPOINT": p.URL, "DISPLAY": ":0",
	}}}
}

func (u *someone) run(args ...string) result {
	u.t.Helper()
	var out, errs bytes.Buffer
	a := &App{Version: "9.9.9", In: strings.NewReader(u.in), Out: &out, Err: &errs, Interactive: u.interactive,
		Getenv: func(k string) string { return u.env[k] }, OpenBrowser: u.visit,
		Sleep: func(ctx context.Context, _ time.Duration) error { return ctx.Err() }}
	code := a.Run(context.Background(), args)
	r := result{code, out.String(), errs.String()}
	if strings.Contains(r.out+r.err, "refresh-secret") || strings.Contains(r.out+r.err, "Bearer") {
		u.t.Errorf("%v printed a secret:\n%s%s", args, r.out, r.err)
	}
	return r
}

// approve answers the sign-in as the console would, after change edits it.
func approve(t *testing.T, landed chan<- string, change func(url.Values)) func(string) error {
	var wg sync.WaitGroup
	t.Cleanup(wg.Wait) // before the fake server closes
	return func(page string) error {
		wg.Go(func() {
			resp, err := http.Get(page)
			if err != nil {
				t.Error(err)
				return
			}
			_ = resp.Body.Close()
			u, _ := url.Parse(page)
			q := url.Values{"code": {goodCode}, "state": {u.Query().Get("state")}, "iss": {u.Scheme + "://" + u.Host}}
			if change != nil {
				change(q)
			}
			resp, err = http.Get(u.Query().Get("redirect_uri") + "?" + q.Encode())
			if err != nil {
				t.Error(err)
				return
			}
			_ = resp.Body.Close()
			if landed != nil {
				landed <- resp.Request.URL.RequestURI()
			}
		})
		return nil
	}
}

func (u *someone) signIn() {
	u.t.Helper()
	u.visit = approve(u.t, nil, nil)
	if r := u.run("login", "--credential-store", "file"); r.code != ExitOK {
		u.t.Fatalf("login: %d %s", r.code, r.err)
	}
}

func TestBrowserLogin(t *testing.T) {
	p := newConsole(t)
	u := p.person(t)
	landed := make(chan string, 1)
	u.visit = approve(t, landed, nil)
	r := u.run("login", "--credential-store", "file")
	if r.code != ExitOK {
		t.Fatalf("%d %s", r.code, r.err)
	}
	contains(t, r.err, "Signed in as riya@acme.example")
	contains(t, r.err, "Acme (acc-1)")
	if got := <-landed; got != "/connect/cli?status=done" {
		t.Errorf("the browser ended up on %s", got)
	}
	if !strings.HasPrefix(p.redirect, "http://127.0.0.1:") {
		t.Errorf("returned to %s", p.redirect)
	}
	if r := u.run("compute", "list-vms"); r.code != ExitOK || !strings.Contains(r.out, "web") {
		t.Errorf("%d %s%s", r.code, r.out, r.err)
	}
	if p.renewals != 0 {
		t.Errorf("%d renewals of a fresh token", p.renewals)
	}
	who := u.run("whoami", "-o", "json")
	contains(t, who.out, `"user": "riya@acme.example"`)
	contains(t, who.out, `"key_kind": "browser"`)

	contains(t, u.run("logout").err, "Signed out")
	if !p.ended["grant-1"] {
		t.Error("logout left the sign-in alive on the server")
	}
	if left, _ := os.ReadDir(filepath.Join(u.env["DATADACK_CONFIG_DIR"], "credentials")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
	if r := u.run("compute", "list-vms"); r.code != ExitAuth {
		t.Errorf("still works after logout: %d", r.code)
	}
}

func TestBrowserLoginRefusals(t *testing.T) {
	for name, c := range map[string]struct {
		change func(url.Values)
		says   string
		status string
	}{
		"declined":       {func(q url.Values) { q.Del("code"); q.Set("error", "access_denied") }, "cancelled in the browser", "cancelled"},
		"another issuer": {func(q url.Values) { q.Set("iss", "https://evil.example") }, "evil.example", "failed"},
		"wrong code":     {func(q url.Values) { q.Set("code", strings.Replace(goodCode, "0", "9", 1)) }, "code_verifier", "failed"},
	} {
		t.Run(name, func(t *testing.T) {
			p := newConsole(t)
			u := p.person(t)
			landed := make(chan string, 1)
			u.visit = approve(t, landed, c.change)
			r := u.run("login", "--credential-store", "file")
			if r.code != ExitAuth {
				t.Errorf("exit %d", r.code)
			}
			contains(t, r.err, c.says)
			if got := <-landed; got != "/connect/cli?status="+c.status {
				t.Errorf("the browser ended up on %s", got)
			}
			if _, err := os.Stat(filepath.Join(u.env["DATADACK_CONFIG_DIR"], "credentials")); err == nil {
				t.Error("something was saved")
			}
		})
	}
}

// Another page on this computer can reach the listener. It must not be able
// to finish the sign-in, or to stop it.
func TestBrowserLoginIgnoresStrangers(t *testing.T) {
	p := newConsole(t)
	u := p.person(t)
	u.visit = func(page string) error {
		q, _ := url.Parse(page)
		back := q.Query().Get("redirect_uri")
		for _, bad := range []string{back + "?code=" + goodCode + "&state=guess", back + "?error=access_denied", strings.TrimSuffix(back, "callback")} {
			resp, err := http.Get(bad)
			if err != nil {
				return err
			}
			_ = resp.Body.Close()
			if resp.StatusCode < 400 {
				t.Errorf("%s: %d", bad, resp.StatusCode)
			}
		}
		return approve(t, nil, nil)(page)
	}
	if r := u.run("login", "--credential-store", "file"); r.code != ExitOK {
		t.Errorf("%d %s", r.code, r.err)
	}
}

func TestLoginOverSSH(t *testing.T) {
	for _, declined := range []bool{false, true} {
		p := newConsole(t)
		p.waits, p.declined = 3, declined
		u := p.person(t)
		u.env["SSH_CONNECTION"] = "1 2 3 4"
		// The page is printed; the test opens it the way the person would.
		pr := &visitor{t: t}
		a := &App{Version: "9.9.9", In: strings.NewReader(""), Out: &bytes.Buffer{}, Err: pr, Interactive: true,
			Getenv:      func(k string) string { return u.env[k] },
			OpenBrowser: func(string) error { t.Error("opened a browser over SSH"); return nil }}
		if declined {
			p.waits = 1 // as shipped, with the real pause
		} else {
			a.Sleep = func(ctx context.Context, _ time.Duration) error { return ctx.Err() }
		}
		code := a.Run(context.Background(), []string{"login", "--credential-store", "file"})
		if p.redirect != p.URL+"/connect/cli" || p.waits != 0 {
			t.Errorf("returned to %s, %d answers left", p.redirect, p.waits)
		}
		if declined {
			if code != ExitAuth {
				t.Errorf("declined: %d", code)
			}
			contains(t, pr.String(), "cancelled in the browser")
			continue
		}
		if code != ExitOK {
			t.Fatalf("%d %s", code, pr.String())
		}
		contains(t, pr.String(), "Signed in as riya@acme.example")
		if r := u.run("compute", "list-vms"); r.code != ExitOK {
			t.Errorf("%d %s", r.code, r.err)
		}
	}

	u := newConsole(t).person(t)
	u.env["SSH_CONNECTION"], u.interactive = "1 2 3 4", false
	r := u.run("login")
	if r.code != ExitUsage {
		t.Errorf("without a terminal: %d", r.code)
	}
	contains(t, r.err, "DATADACK_ACCESS_KEY")
}

// visitor is a screen: it opens the sign-in page as soon as it is printed.
type visitor struct {
	bytes.Buffer
	t *testing.T
}

func (v *visitor) Write(b []byte) (int, error) {
	for _, w := range strings.Fields(string(b)) {
		if strings.Contains(w, "/oauth/authorize?") {
			resp, err := http.Get(w)
			if err != nil {
				v.t.Error(err)
			} else {
				_ = resp.Body.Close()
			}
		}
	}
	return v.Buffer.Write(b)
}

func TestSignInAgainReplacesTheOldOne(t *testing.T) {
	p := newConsole(t)
	u := p.person(t)
	u.signIn()
	u.signIn()
	if !p.ended["grant-1"] || len(p.ended) != 1 {
		t.Errorf("ended: %v", p.ended)
	}
	u.visit = approve(t, nil, nil)
	if r := u.run("login", "--account-id", "acc-9"); r.code != ExitUsage || !strings.Contains(r.err, "acc-9") {
		t.Errorf("wrong account: %d %s", r.code, r.err)
	}
	if r := u.run("compute", "list-vms"); r.code != ExitOK {
		t.Errorf("the saved sign-in broke: %s", r.err)
	}
}

// Scripts run commands side by side. All of them need a new token at once,
// and a refresh token used twice would sign the person out.
func TestCommandsRenewingTogether(t *testing.T) {
	p := newConsole(t)
	p.ttl = 30 // already due for renewal
	u := p.person(t)
	u.signIn()
	p.mu.Lock()
	p.ttl = 900
	p.mu.Unlock()
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			if r := u.run("compute", "list-vms"); r.code != ExitOK {
				t.Errorf("%d %s", r.code, r.err)
			}
		})
	}
	wg.Wait()
	if p.renewals != 1 || len(p.ended) != 0 {
		t.Errorf("%d renewals, ended %v", p.renewals, p.ended)
	}
}

func TestEndedSignInSaysSo(t *testing.T) {
	p := newConsole(t)
	p.ttl = 30
	u := p.person(t)
	u.signIn()
	p.ended["grant-1"] = true
	r := u.run("compute", "list-vms")
	if r.code != ExitAuth {
		t.Errorf("exit %d", r.code)
	}
	contains(t, r.err, "your sign-in has ended: access was revoked")
	contains(t, r.err, "datadack login")
}
