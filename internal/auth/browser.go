package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// Browser sign-in: the authorization-code flow with PKCE (RFC 7636, RFC 8252)
// against the platform's OAuth server. The person approves in the console and
// picks one account; the CLI gets a short access token and a refresh token
// that works once and is replaced each time.

const (
	// KindBrowser is a sign-in approved in the browser.
	KindBrowser = "browser"
	// DonePage is the console page the browser is sent to when a sign-in is
	// over.
	DonePage = "/connect/cli"

	clientID   = "datadack-cli"
	tokenPath  = "/oauth/token"
	codePrefix = "ddmcpa_"
	waitGrant  = "urn:datadack:params:oauth:grant-type:cli-wait"
	// matchLetters and the way MatchCode uses them are the platform's too
	// (cloud_platform apps/auth/oauth/cli.go).
	matchLetters = "BCDFGHJKLMNPQRSTVWXZ23456789"
)

// Browser is a browser sign-in's refresh token.
type Browser struct {
	id      string
	refresh string
}

// Kind is browser.
func (Browser) Kind() string { return KindBrowser }

// ID names the sign-in, as the audit trail does. It is not secret.
func (b Browser) ID() string { return b.id }

// Marshal returns what is stored.
func (b Browser) Marshal() string { return b.id + " " + b.refresh }

// String keeps the token out of any formatted output.
func (b Browser) String() string { return "browser:" + b.id }

// GoString does the same for %#v.
func (b Browser) GoString() string { return b.String() }

func parseBrowser(s string) (Browser, error) {
	id, refresh, ok := strings.Cut(strings.TrimSpace(s), " ")
	if !ok || id == "" || refresh == "" {
		return Browser{}, errors.New("the stored sign-in is damaged; sign in again")
	}
	return Browser{id: id, refresh: refresh}, nil
}

// Exchange cannot be used directly: the replacement refresh token would be
// lost. Session.Token renews it under a lock instead.
func (Browser) Exchange(context.Context, PostFunc) (Token, error) {
	return Token{}, errors.New("a browser sign-in is renewed by its session")
}

func (b Browser) renew(ctx context.Context, post PostFunc) (Token, Browser, error) {
	g, err := grant(ctx, post, map[string]any{"grant_type": "refresh_token", "refresh_token": b.refresh})
	return g.Token, g.Credential, err
}

// Revoke ends the sign-in on the server.
func (b Browser) Revoke(ctx context.Context, post PostFunc) error {
	_, err := post(ctx, "/oauth/revoke", map[string]any{"client_id": clientID, "token": b.refresh})
	return err
}

// Grant is a finished sign-in.
type Grant struct {
	Token       Token
	Credential  Browser
	Email       string
	AccountID   string
	AccountName string
	Ends        time.Time
}

func grant(ctx context.Context, post PostFunc, body map[string]any) (Grant, error) {
	body["client_id"] = clientID
	started := time.Now()
	raw, err := post(ctx, tokenPath, body)
	if err != nil {
		return Grant{}, err
	}
	var out struct {
		AccessToken  string    `json:"access_token"`
		RefreshToken string    `json:"refresh_token"`
		ExpiresIn    int       `json:"expires_in"`
		AccountID    string    `json:"account_id"`
		AccountName  string    `json:"account_name"`
		Email        string    `json:"email"`
		Ends         time.Time `json:"session_expires_at"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.AccessToken == "" || out.RefreshToken == "" {
		return Grant{}, errors.New("the sign-in answer held no token")
	}
	t := Token{Value: out.AccessToken, Expires: started.Add(time.Duration(out.ExpiresIn) * time.Second)}
	id := t.claims().CredentialID
	if id == "" {
		return Grant{}, errors.New("the sign-in answer held no sign-in id")
	}
	return Grant{Token: t, Credential: Browser{id: id, refresh: out.RefreshToken},
		Email: out.Email, AccountID: out.AccountID, AccountName: out.AccountName, Ends: out.Ends}, nil
}

// Flow is one attempt to sign in with the browser.
type Flow struct {
	endpoint, redirect, state, verifier string
}

// NewFlow starts an attempt. callback is the CLI's own listener, or "" when
// the browser is on another computer and the CLI will Collect the answer.
func NewFlow(endpoint, callback string) *Flow {
	f := &Flow{endpoint: endpoint, redirect: callback, state: rand.Text(), verifier: rand.Text() + rand.Text()}
	if callback == "" {
		f.redirect = endpoint + DonePage
	}
	return f
}

// URL is the page to open.
func (f *Flow) URL(device string) string {
	q := url.Values{
		"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {f.redirect}, "state": {f.state},
		"code_challenge": {f.challenge()}, "code_challenge_method": {"S256"},
	}
	if device != "" {
		q.Set("device", device)
	}
	return f.endpoint + "/oauth/authorize?" + q.Encode()
}

func (f *Flow) challenge() string {
	sum := sha256.Sum256([]byte(f.verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// MatchCode is shown here and on the approval page, for the person to compare.
func (f *Flow) MatchCode() string {
	sum := sha256.Sum256([]byte("datadack-cli-match:" + f.challenge()))
	out := make([]byte, 0, 9)
	for i, b := range sum[:8] {
		if i == 4 {
			out = append(out, '-')
		}
		out = append(out, matchLetters[int(b)%len(matchLetters)])
	}
	return string(out)
}

// Collect asks once whether the person has approved. Until they decide, the
// error is an api.Error with code authorization_pending.
func (f *Flow) Collect(ctx context.Context, post PostFunc) (Grant, error) {
	return grant(ctx, post, map[string]any{"grant_type": waitGrant, "code_verifier": f.verifier})
}

// ErrDeclined is a person pressing Cancel.
var ErrDeclined = errors.New("the sign-in was cancelled in the browser")

// Mine reports an answer to this attempt, not to another or a made-up one.
func (f *Flow) Mine(q url.Values) bool {
	return subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(f.state)) == 1
}

// Code reads the answer the browser brought back.
func (f *Flow) Code(q url.Values) (string, error) {
	switch {
	case !f.Mine(q):
		return "", errors.New("the browser's answer belongs to another sign-in")
	case q.Get("iss") != "" && q.Get("iss") != f.endpoint:
		return "", fmt.Errorf("the answer came from %s, not %s", q.Get("iss"), f.endpoint)
	case q.Get("error") == "access_denied":
		return "", ErrDeclined
	case q.Get("error") != "":
		return "", fmt.Errorf("sign-in refused: %s", q.Get("error_description"))
	}
	return CheckCode(q.Get("code"))
}

// CheckCode checks that a code looks like one.
func CheckCode(s string) (string, error) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, codePrefix) || len(s) < len(codePrefix)+32 || strings.ContainsAny(s, " \t\r\n") {
		return "", errors.New("that is not the code from the browser; it starts with " + codePrefix)
	}
	return s, nil
}

// Finish trades the code for a sign-in.
func (f *Flow) Finish(ctx context.Context, post PostFunc, code string) (Grant, error) {
	return grant(ctx, post, map[string]any{
		"grant_type": "authorization_code", "code": code, "code_verifier": f.verifier, "redirect_uri": f.redirect,
	})
}
