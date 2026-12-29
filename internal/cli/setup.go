package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/DataDack/cli/internal/auth"
	"github.com/DataDack/cli/internal/brand"
	"github.com/DataDack/cli/internal/catalog"
	"github.com/DataDack/cli/internal/output"
)

const storeHelp = "where to keep the key: keychain or file (default: the OS keychain when there is one)"

func (a *App) saveProfile(p *auth.Profile) error {
	a.cfg.Profiles[a.profile] = p
	return fail(ExitError, a.cfg.Save(a.dir))
}

func (a *App) configureCmd() *cobra.Command {
	var store string
	c := &cobra.Command{
		Use: "configure", GroupID: "setup", Args: cobra.NoArgs,
		Short: "Save an endpoint, account, output format and key for a profile",
		Long: `Save settings for a profile.

Without options it asks for each setting. With --endpoint, --account-id or --output it saves just those and asks nothing, which suits a script.`,
		Example: named(`Use another account in the profile "staging":
  {cmd} configure --profile staging --account-id ACCOUNT_ID

Print JSON unless told otherwise:
  {cmd} configure --output json`),
		RunE: func(c *cobra.Command, _ []string) error {
			p := *a.current()
			set := false
			if c.Flags().Changed("endpoint") {
				e, err := auth.CheckEndpoint(a.flags.endpoint)
				if err != nil {
					return usage(err)
				}
				p.Endpoint, set = e, true
			}
			if c.Flags().Changed("account-id") {
				p.AccountID, set = a.flags.account, true
			}
			if c.Flags().Changed("output") {
				p.Output, set = a.flags.output, true
			}
			if set {
				if err := a.saveProfile(&p); err != nil {
					return err
				}
				a.say("Saved profile %s.", a.profile)
				return nil
			}
			if !a.Interactive {
				return usage(errors.New("nothing to save: pass --endpoint, --account-id or --output"))
			}
			ans, err := a.ask(fmt.Sprintf("API endpoint [%s]:", first(p.Endpoint, auth.DefaultEndpoint)))
			if err != nil {
				return err
			}
			if p.Endpoint, err = auth.CheckEndpoint(first(ans, p.Endpoint, auth.DefaultEndpoint)); err != nil {
				return usage(err)
			}
			if ans, err = a.ask(fmt.Sprintf("Output, one of table, json, yaml, text [%s]:", first(p.Output, "table"))); err != nil {
				return err
			}
			if p.Output = first(ans, p.Output, "table"); !slices.Contains(output.Formats, p.Output) {
				return usage(fmt.Errorf("output is one of %s", strings.Join(output.Formats, ", ")))
			}
			if ans, err = a.ask(fmt.Sprintf("Account id [%s]:", first(p.AccountID, "from the key"))); err != nil {
				return err
			}
			p.AccountID = first(ans, p.AccountID)
			if err := a.saveProfile(&p); err != nil {
				return err
			}
			a.say("Saved profile %s.", a.profile)
			if ans, err = a.ask("Sign in with an access key now? [y/N]"); err != nil || !yes(ans) {
				return nil
			}
			cred, err := a.readAccessKey("")
			if err != nil {
				return err
			}
			return a.signIn(c, cred, p.Endpoint, store)
		},
	}
	c.Flags().StringVar(&store, "credential-store", "", storeHelp)
	return c
}

func (a *App) loginCmd() *cobra.Command {
	var key, noBrowser bool
	var signingFile, store string
	c := &cobra.Command{
		Use: "login", GroupID: "setup", Args: cobra.NoArgs,
		Short: "Sign in with your browser, an access key or a signing key",
		Long: `Sign in and save the sign-in for this profile.

Your browser opens, and you approve and pick the account there. The sign-in is for that account only and lasts 24 hours. For another account, sign in with another --profile. Over SSH a page to open on your own computer is shown instead.

A key is never taken as an option's value, because that would leave it in your shell history. In CI, set DATADACK_ACCESS_KEY instead of signing in.`,
		Example: named(`Sign in with your browser:
  {cmd} login

Sign in from a browser on another computer:
  {cmd} login --no-browser

Sign in with an sk_ access key from a file:
  {cmd} login --key < key.txt

Sign in with an Ed25519 signing key:
  {cmd} login --signing-key-file key.pem`),
		RunE: func(c *cobra.Command, _ []string) error {
			if key && signingFile != "" || noBrowser && (key || signingFile != "") {
				return usage(errors.New("choose one of --key, --signing-key-file and --no-browser"))
			}
			endpoint, err := a.endpoint()
			if err != nil {
				return err
			}
			if !key && signingFile == "" {
				return a.browserLogin(c, endpoint, store, noBrowser)
			}
			var cred auth.Credential
			if key {
				if cred, err = a.readAccessKey("--key"); err != nil {
					return err
				}
			} else {
				if err := privateKeyFile(signingFile); err != nil {
					return usage(err)
				}
				raw, err := os.ReadFile(signingFile)
				if err != nil {
					return usage(err)
				}
				if cred, err = auth.NewSigningKey(raw); err != nil {
					return usage(err)
				}
			}
			return a.signIn(c, cred, endpoint, store)
		},
	}
	c.Flags().BoolVar(&noBrowser, "no-browser", false, "sign in from a browser on another computer")
	c.Flags().BoolVar(&key, "key", false, "sign in with an access key: asks for its ID and secret, or reads the secret from stdin")
	c.Flags().StringVar(&signingFile, "signing-key-file", "", "sign in with the Ed25519 private key in this file")
	c.Flags().StringVar(&store, "credential-store", "", storeHelp)
	return c
}

func privateKeyFile(p string) error {
	st, err := os.Stat(p)
	if err != nil {
		return err
	}
	if runtime.GOOS != "windows" && st.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%s can be read by other users; run: chmod 600 %q", p, p)
	}
	return nil
}

// signIn proves the key works before anything is saved.
func (a *App) signIn(c *cobra.Command, cred auth.Credential, endpoint, store string) error {
	ctx := c.Context()
	a.use(endpoint, cred, nil)
	t, err := a.session.Token(ctx, false)
	if err != nil {
		return signInError(err)
	}
	p := *a.current()
	p.Endpoint = endpoint
	accounts := []accountRow(nil)
	if bound := t.BoundAccount(); bound != "" {
		if want := a.flags.account; want != "" && want != bound {
			return usage(fmt.Errorf("this key belongs to account %s, not %s", bound, want))
		}
		p.AccountID = bound
	} else if a.flags.account != "" {
		p.AccountID = a.flags.account
	} else {
		if accounts, err = a.myAccounts(ctx); err != nil {
			return err
		}
		known := false
		for _, r := range accounts {
			known = known || r.ID == p.AccountID
		}
		if !known {
			p.AccountID = ""
		}
		if len(accounts) == 1 {
			p.AccountID = accounts[0].ID
		}
	}
	if err := auth.SaveCredential(store, a.dir, a.profile, &p, endpoint, cred); err != nil {
		return fail(ExitError, err)
	}
	if err := a.saveProfile(&p); err != nil {
		return err
	}
	where := "the OS keychain"
	if p.CredentialStore == "file" {
		where = "a private file under " + a.dir
	}
	a.say("Signed in as profile %s with key %s. The key is in %s.", a.profile, p.CredentialID, where)
	if p.AccountID != "" {
		a.say("Account: %s", p.AccountID)
		return nil
	}
	a.say("You belong to several accounts. Pass --account-id, or save one with: %s configure --account-id ID", brand.Binary)
	for _, r := range accounts {
		a.say("  %s  %s", r.ID, r.Name)
	}
	return nil
}

func (a *App) logoutCmd() *cobra.Command {
	return &cobra.Command{
		Use: "logout", GroupID: "setup", Args: cobra.NoArgs,
		Short: "Sign out of a profile on this computer",
		Long: `Remove a profile's saved sign-in from this computer.

A browser sign-in is also ended on the server. A key itself stays valid:
delete it in the console to revoke it.`,
		RunE: func(c *cobra.Command, _ []string) error {
			p := *a.current()
			if p.CredentialStore == "" {
				a.say("Profile %s is not signed in.", a.profile)
				return nil
			}
			endpoint, err := auth.CheckEndpoint(first(p.Endpoint, auth.DefaultEndpoint))
			if err != nil {
				return usage(err)
			}
			cred, _, _ := auth.LoadCredential(a.dir, a.profile, &p, endpoint)
			if err := auth.RemoveCredential(a.dir, a.profile, &p, endpoint); err != nil {
				return fail(ExitError, err)
			}
			if err := a.saveProfile(&p); err != nil {
				return err
			}
			if b, ok := cred.(auth.Browser); ok {
				if err := b.Revoke(c.Context(), a.newClient(endpoint).Post); err != nil {
					a.say("Signed out of profile %s here, but the server could not be told (%s). End the sign-in in the console: Security credentials > Connected apps.", a.profile, err)
					return nil
				}
				a.say("Signed out of profile %s.", a.profile)
				return nil
			}
			a.say("Signed out of profile %s. The key is still valid; delete it in the console to revoke it.", a.profile)
			return nil
		},
	}
}

func (a *App) whoamiCmd() *cobra.Command {
	return &cobra.Command{
		Use: "whoami", GroupID: "setup", Args: cobra.NoArgs,
		Short: "Show the user, account, key and endpoint in use",
		RunE: func(c *cobra.Command, _ []string) error {
			if err := a.connect(); err != nil {
				return err
			}
			t, err := a.session.Token(c.Context(), true)
			if err != nil {
				return a.sessionError(err)
			}
			account, err := a.resolveAccount(c.Context())
			if err != nil {
				return err
			}
			profile := a.profile
			if a.Getenv("DATADACK_ACCESS_KEY") != "" && !a.profileSet {
				profile = "(DATADACK_ACCESS_KEY)"
			}
			return a.print(map[string]any{
				"profile": profile, "endpoint": a.client.Endpoint, "account_id": account, "user": t.Email(),
				"key_kind": a.session.Credential.Kind(), "key_id": a.session.Credential.ID(),
			}, nil)
		},
	}
}

// tokenCmd lets another program on this computer, such as Terraform, act as a
// saved profile without reading the key.
func (a *App) tokenCmd() *cobra.Command {
	return &cobra.Command{
		Use: "token", GroupID: "setup", Args: cobra.NoArgs,
		Short: "Print a short-lived token for another program",
		Long: `Print a short-lived token for the API, with the account and endpoint it is for. Programs such as the DataDack Terraform provider run this command to use your sign-in without seeing your key.

Whoever has the token can act as you until it expires, so keep it out of logs and files.`,
		Example: named(`Print a token for the profile "staging":
  {cmd} token --profile staging --output json`),
		RunE: func(c *cobra.Command, _ []string) error {
			if err := a.connect(); err != nil {
				return err
			}
			t, err := a.session.Token(c.Context(), true)
			if err != nil {
				return a.sessionError(err)
			}
			account, err := a.resolveAccount(c.Context())
			if err != nil {
				return err
			}
			return a.print(map[string]any{
				"access_token": t.Value, "expires_at": t.Expires.UTC().Format(time.RFC3339), "account_id": account, "endpoint": a.client.Endpoint,
			}, nil)
		},
	}
}

// versionLine is all a person asking for the version wants to see.
func (a *App) versionLine() string { return "DataDack CLI " + a.Version + "\n" }

func (a *App) versionCmd() *cobra.Command {
	return &cobra.Command{
		Use: "version", GroupID: "setup", Args: cobra.NoArgs,
		Short: "Show the version of this CLI",
		Long:  "Show the version of this CLI. With --output json it adds the build details that support may ask for.",
		Example: named(`Show the version:
  {cmd} version

Show the build details too:
  {cmd} version --output json`),
		RunE: func(*cobra.Command, []string) error {
			if a.flags.output == "table" {
				_, err := io.WriteString(a.Out, a.versionLine())
				return fail(ExitError, err)
			}
			return a.print(map[string]any{
				"version": a.Version, "platform": runtime.GOOS + "/" + runtime.GOARCH,
				"go": strings.TrimPrefix(runtime.Version(), "go"), "catalogue": catalog.Source(),
			}, nil)
		},
	}
}
