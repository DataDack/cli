package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"time"

	"github.com/spf13/cobra"

	"github.com/DataDack/ddack-cli/internal/api"
	"github.com/DataDack/ddack-cli/internal/auth"
	"github.com/DataDack/ddack-cli/internal/brand"
)

// browserWait is a little less than the 15 minutes the platform keeps an
// unanswered sign-in.
const browserWait = 14 * time.Minute

// waitBetween is the pause between two questions to the platform.
const waitBetween = 2 * time.Second

// browserLogin signs in through the console. The person approves there and
// picks the account.
func (a *App) browserLogin(c *cobra.Command, endpoint, store string, elsewhere bool) error {
	ctx, cancel := context.WithTimeout(c.Context(), browserWait)
	defer cancel()
	client := a.newClient(endpoint)
	device, _ := os.Hostname()

	var g auth.Grant
	var err error
	if elsewhere || a.browserIsElsewhere() {
		g, err = a.waitLogin(ctx, auth.NewFlow(endpoint, ""), device, client)
	} else {
		g, err = a.localLogin(ctx, endpoint, device, client.Post)
	}
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return fail(ExitAuth, fmt.Errorf("nobody finished the sign-in in the browser; run %s login again", brand.Binary))
		}
		return err
	}
	a.hide(g.Credential.Marshal())
	a.hide(g.Token.Value)
	if want := a.flags.account; want != "" && want != g.AccountID {
		_ = g.Credential.Revoke(ctx, client.Post)
		return usage(fmt.Errorf("you picked account %s in the browser, not %s; nothing was saved", g.AccountID, want))
	}

	p := *a.current()
	previous, _, _ := auth.LoadCredential(a.dir, a.profile, &p, endpoint)
	p.Endpoint, p.AccountID = endpoint, g.AccountID
	if err := auth.SaveCredential(store, a.dir, a.profile, &p, endpoint, g.Credential); err != nil {
		_ = g.Credential.Revoke(ctx, client.Post)
		return fail(ExitError, err)
	}
	if err := a.saveProfile(&p); err != nil {
		return err
	}
	if st, err := auth.OpenStore(p.CredentialStore, a.dir); err == nil {
		a.use(endpoint, g.Credential, st)
		a.session.Seed(g.Token)
	}
	if old, ok := previous.(auth.Browser); ok {
		_ = old.Revoke(ctx, client.Post) // replaced; leave nothing behind in Connected apps
	}
	a.say("Signed in as %s.", g.Email)
	a.say("Account: %s (%s)", g.AccountName, g.AccountID)
	a.say("This sign-in ends on %s. Try: %s compute list-vms", g.Ends.Local().Format("2 January 2006"), brand.Binary)
	return nil
}

// localLogin waits for the browser on this computer to come back to a
// listener that only this computer can reach.
func (a *App) localLogin(ctx context.Context, endpoint, device string, post auth.PostFunc) (auth.Grant, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return auth.Grant{}, fail(ExitError, fmt.Errorf("could not listen for the browser: %w; try --no-browser", err))
	}
	flow := auth.NewFlow(endpoint, "http://"+ln.Addr().String()+"/callback")

	type answer struct {
		g   auth.Grant
		err error
	}
	done := make(chan answer, 1)
	busy := make(chan struct{}, 1) // one callback at a time
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/callback" {
			http.NotFound(w, r)
			return
		}
		select {
		case busy <- struct{}{}:
		default:
			http.Error(w, "This sign-in is already being finished.", http.StatusConflict)
			return
		}
		code, err := flow.Code(r.URL.Query())
		if err != nil && !flow.Mine(r.URL.Query()) {
			// Not our browser tab. Keep waiting for the real one.
			<-busy
			http.Error(w, "This page is not part of the sign-in that is waiting.", http.StatusBadRequest)
			return
		}
		var g auth.Grant
		if err == nil {
			g, err = flow.Finish(ctx, post, code)
		}
		status := "done"
		if errors.Is(err, auth.ErrDeclined) {
			status = "cancelled"
		} else if err != nil {
			status = "failed"
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		http.Redirect(w, r, endpoint+auth.DonePage+"?"+url.Values{"status": {status}}.Encode(), http.StatusFound)
		done <- answer{g, err}
	})}
	go func() { _ = srv.Serve(ln) }()
	defer func() {
		stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(stop) // lets the browser have its answer
	}()

	page := flow.URL(device)
	if err := a.openBrowser(page); err != nil {
		a.say("Open this page to sign in:\n\n  %s\n", page)
	} else {
		a.say("Your browser is opening. If it does not, open this page:\n\n  %s\n", page)
	}
	a.say("Waiting for you to approve it there. Press Ctrl-C to cancel.")
	select {
	case r := <-done:
		return r.g, browserError(r.err)
	case <-ctx.Done():
		return auth.Grant{}, fail(ExitAuth, errors.New("sign-in cancelled"))
	}
}

// waitLogin is for a terminal on another computer, which the browser cannot
// reach: it asks the platform until the person has answered. The same code on
// the page and here tells them the page belongs to this terminal.
func (a *App) waitLogin(ctx context.Context, flow *auth.Flow, device string, client *api.Client) (auth.Grant, error) {
	if !a.Interactive {
		return auth.Grant{}, usage(errors.New("browser sign-in needs a terminal; for a script or CI set DATADACK_ACCESS_KEY"))
	}
	a.say("Open this page in the browser on your own computer:\n\n  %s\n", flow.URL(device))
	a.say("Check that it shows this code: %s\n", flow.MatchCode())
	a.say("Waiting for you to approve it there. Press Ctrl-C to cancel.")
	failures := 0
	for {
		if err := client.Sleep(ctx, waitBetween); err != nil {
			return auth.Grant{}, fail(ExitAuth, errors.New("sign-in cancelled"))
		}
		g, err := flow.Collect(ctx, client.Post)
		var ae *api.Error
		var ne *api.NetworkError
		switch {
		case errors.As(err, &ae) && ae.Code == "authorization_pending":
			failures = 0
			continue
		case errors.As(err, &ae) && ae.Code == "access_denied":
			return auth.Grant{}, browserError(auth.ErrDeclined)
		case (errors.As(err, &ne) || ae != nil && (ae.Status == http.StatusTooManyRequests || ae.Status >= 500)) && failures < 10:
			failures++ // a short outage must not lose the approval
			continue
		}
		return g, browserError(err)
	}
}

func browserError(err error) error {
	var ae *api.Error
	var ne *api.NetworkError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ne), errors.As(err, &ae) && (ae.Status == http.StatusTooManyRequests || ae.Status >= 500):
		return classify(err)
	case ae != nil:
		return fail(ExitAuth, fmt.Errorf("sign-in refused: %w", err))
	}
	return fail(ExitAuth, err)
}

// browserIsElsewhere guesses that a browser opened here would not be seen by
// the person: they are connected over SSH, or there is no desktop.
func (a *App) browserIsElsewhere() bool {
	if a.Getenv("SSH_CONNECTION") != "" || a.Getenv("SSH_TTY") != "" {
		return true
	}
	return runtime.GOOS == "linux" && a.Getenv("DISPLAY") == "" && a.Getenv("WAYLAND_DISPLAY") == "" && a.Getenv("WSL_DISTRO_NAME") == ""
}

func openBrowser(page string) error {
	name, args := "xdg-open", []string{page}
	switch runtime.GOOS {
	case "darwin":
		name = "open"
	case "windows":
		name, args = "rundll32", []string{"url.dll,FileProtocolHandler", page}
	}
	cmd := exec.Command(name, args...) // no shell, and page is built from a checked endpoint
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func (a *App) openBrowser(page string) error {
	if a.OpenBrowser != nil {
		return a.OpenBrowser(page)
	}
	return openBrowser(page)
}
