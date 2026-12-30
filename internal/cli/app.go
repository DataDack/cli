// Package cli is the ddc command.
package cli

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/DataDack/cli/internal/api"
	"github.com/DataDack/cli/internal/auth"
	"github.com/DataDack/cli/internal/brand"
	"github.com/DataDack/cli/internal/catalog"
	"github.com/DataDack/cli/internal/output"
	"github.com/DataDack/cli/internal/update"
)

// App is one run of the command. Its fields are the outside world, so tests
// can replace it.
type App struct {
	Version string
	In      io.Reader
	Out     io.Writer
	Err     io.Writer
	Getenv  func(string) string
	// LookupEnv tells an empty variable from one that is not set.
	LookupEnv func(string) (string, bool)
	// Width is the terminal's, or 0 when Out is not one.
	Width int
	// ErrTerminal: Err is a terminal.
	ErrTerminal bool
	// Interactive: a person can answer a prompt.
	Interactive bool
	// OpenBrowser opens a page; nil uses the system's browser.
	OpenBrowser func(string) error
	// ReadHidden reads a line without echoing it.
	ReadHidden func() (string, error)
	// Sleep is used between retries and between --wait checks.
	Sleep func(ctx context.Context, d time.Duration) error
	// Releases is where new versions are; empty is GitHub.
	Releases string
	// Executable is the file an update replaces.
	Executable func() (string, error)
	// Detach starts the daily check for a new version; nil never looks.
	Detach func(exe string, args ...string) error

	flags struct {
		profile, endpoint, account, output, query, color string
		columns                                          []string
		yes, debug, noPager                              bool
	}
	profileSet bool

	// What each command was made from, for its help page.
	tools  map[*cobra.Command]*catalog.Tool
	groups map[*cobra.Command]*catalog.Group

	tab     bool // a shell asks for suggestions
	reader  *bufio.Reader
	secrets []string
	stdin   string // which flag already used stdin

	dir     string
	cfg     *auth.Config
	profile string
	client  *api.Client
	session *auth.Session
	account string
}

// New is an App on the real terminal.
func New(version string) *App {
	fd := int(os.Stdin.Fd())
	width := 0
	if out := int(os.Stdout.Fd()); term.IsTerminal(out) && canColour(os.Stdout) {
		if w, _, err := term.GetSize(out); err == nil && w > 0 {
			width = w
		} else {
			width = 80
		}
	}
	return &App{
		Width: width, ErrTerminal: term.IsTerminal(int(os.Stderr.Fd())) && canColour(os.Stderr),
		Version: version, In: os.Stdin, Out: os.Stdout, Err: os.Stderr, Getenv: os.Getenv, LookupEnv: os.LookupEnv,
		Interactive: term.IsTerminal(fd) && term.IsTerminal(int(os.Stderr.Fd())),
		ReadHidden: func() (string, error) {
			b, err := term.ReadPassword(fd)
			return string(b), err
		},
		Executable: update.Executable, Detach: update.Detach,
	}
}

// Run executes the command line and returns the exit code.
func (a *App) Run(ctx context.Context, args []string) int {
	a.reader = bufio.NewReader(a.In)
	a.tab = isTab(args)
	root, err := a.root()
	var ran *cobra.Command
	if err == nil {
		a.tabSections(root, args)
		root.SetArgs(wantsHelp(args))
		root.SetIn(a.reader)
		root.SetOut(a.Out)
		root.SetErr(a.Err)
		ran, err = root.ExecuteContextC(ctx)
	}
	if err == nil {
		a.afterCommand(ran)
		return ExitOK
	}
	code := ExitUsage // cobra's own errors: an unknown command or flag
	var x *Exit
	if errors.As(err, &x) {
		code = x.Code
	}
	a.problem(err)
	if ctx.Err() != nil {
		return 130
	}
	a.afterCommand(ran) // a new version may be what helps
	return code
}

// say writes one message to stderr. Everything the person sees that is not
// the result goes through here, so a secret can never slip into it.
func (a *App) say(format string, args ...any) {
	_, _ = fmt.Fprintln(a.Err, a.safe(fmt.Sprintf(format, args...)))
}

func (a *App) hide(s string) {
	if len(s) >= 4 {
		a.secrets = append(a.secrets, s)
	}
}

func (a *App) root() (*cobra.Command, error) {
	root := &cobra.Command{
		Use:           brand.Binary,
		Short:         "Manage DataDack Cloud from the command line",
		Version:       a.Version,
		SilenceErrors: true,
		SilenceUsage:  true,
		Args:          cobra.ArbitraryArgs,
		RunE:          a.onlyHelp,
	}
	root.SetVersionTemplate(a.versionLine())
	root.SetHelpFunc(func(c *cobra.Command, _ []string) { a.showHelp(c) })
	root.SetHelpCommand(&cobra.Command{ // wantsHelp does most of it
		Use: "help", GroupID: "setup", Hidden: true, Short: "Read the manual, or a command's page",
		Run: func(c *cobra.Command, _ []string) { a.showHelp(c.Root()) },
	})
	a.tools, a.groups = map[*cobra.Command]*catalog.Tool{}, map[*cobra.Command]*catalog.Group{}
	root.SetFlagErrorFunc(func(c *cobra.Command, err error) error {
		return misuse(c, err)
	})
	f := root.PersistentFlags()
	f.StringVar(&a.flags.profile, "profile", "", "saved profile to use (env DATADACK_PROFILE)")
	f.StringVar(&a.flags.endpoint, "endpoint", "", "API address (env DATADACK_ENDPOINT)")
	f.StringVar(&a.flags.account, "account-id", "", "account to act in (env DATADACK_ACCOUNT_ID)")
	f.StringVarP(&a.flags.output, "output", "o", "", "output format: table, json, yaml or text (default table)")
	f.StringVar(&a.flags.query, "query", "", `part of the result to print, such as "id" or "[0].name"`)
	f.StringSliceVar(&a.flags.columns, "columns", nil, "fields to show, separated by commas, for table and text output")
	f.BoolVarP(&a.flags.yes, "yes", "y", false, "do not ask for confirmation")
	f.StringVar(&a.flags.color, "color", "auto", "use colours: on, off, or auto for only on a terminal (default auto)")
	f.BoolVar(&a.flags.noPager, "no-pager", false, "print help without a pager")
	f.BoolVar(&a.flags.debug, "debug", false, "print each request's method, path, status and time")
	_ = root.RegisterFlagCompletionFunc("output", cobra.FixedCompletions(output.Formats, cobra.ShellCompDirectiveNoFileComp))
	_ = root.RegisterFlagCompletionFunc("color", cobra.FixedCompletions([]string{"auto", "on", "off"}, cobra.ShellCompDirectiveNoFileComp))
	_ = root.RegisterFlagCompletionFunc("account-id", a.suggestAccounts)
	_ = root.RegisterFlagCompletionFunc("profile", a.suggestProfiles)
	for _, name := range []string{"endpoint", "query", "columns"} {
		_ = root.RegisterFlagCompletionFunc(name, cobra.NoFileCompletions)
	}
	root.PersistentPreRunE = func(c *cobra.Command, _ []string) error {
		a.profileSet = c.Flags().Changed("profile")
		if err := a.settings(); err != nil {
			return err
		}
		a.moveSettings(c)
		return nil
	}

	root.AddGroup(&cobra.Group{ID: "services", Title: "Services:"}, &cobra.Group{ID: "setup", Title: "Setup:"})
	groups, err := catalog.Enabled()
	if err != nil {
		return nil, err
	}
	for i := range groups {
		c := a.groupCmd(&groups[i])
		a.groups[c] = &groups[i]
		root.AddCommand(c)
	}
	root.AddCommand(a.loginCmd(), a.logoutCmd(), a.whoamiCmd(), a.tokenCmd(), a.configureCmd(), a.updateCmd(), a.versionCmd(), a.manPagesCmd(), a.docsJSONCmd())
	root.SetCompletionCommandGroupID("setup")
	root.InitDefaultCompletionCmd()
	for _, c := range root.Commands() {
		if c.Name() == "completion" {
			c.Short = "Print the script that makes Tab complete commands"
			ownBashScript(c)
		}
	}
	root.InitDefaultHelpCmd() // cobra would add it later, without a heading
	return root, nil
}

func (a *App) onlyHelp(c *cobra.Command, args []string) error {
	if len(args) == 0 {
		_, err := io.WriteString(a.Out, a.shortPage(c).Text(cmp.Or(a.Width, 80), a.outStyle()))
		return fail(ExitError, err)
	}
	msg := fmt.Sprintf("there is no command \"%s %s\"", c.CommandPath(), args[0])
	c.SuggestionsMinimumDistance = 2
	if s := c.SuggestionsFor(args[0]); len(s) > 0 {
		msg += "\n\nDid you mean:"
		for _, name := range s {
			msg += "\n  " + c.CommandPath() + " " + name
		}
	}
	return usage(errors.New(msg + "\n\nTo see all commands:\n  " + c.CommandPath()))
}

// misuse is a wrong option or input of a command.
func misuse(c *cobra.Command, err error) error {
	return usage(fmt.Errorf("%w\n\nTo see the options:\n  %s help", err, c.CommandPath()))
}

// named puts the command's name into help text.
func named(s string) string { return strings.ReplaceAll(s, "{cmd}", brand.Binary) }

func first(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// settings reads the config and resolves the profile and output format.
func (a *App) settings() error {
	var err error
	if a.dir = a.Getenv("DATADACK_CONFIG_DIR"); a.dir == "" {
		if a.dir, err = auth.Dir(); err != nil {
			return fail(ExitError, err)
		}
	}
	if a.cfg, err = auth.LoadConfig(a.dir); err != nil {
		return fail(ExitError, err)
	}
	a.profile = first(a.flags.profile, a.Getenv("DATADACK_PROFILE"), auth.DefaultProfile)
	if err := auth.CheckProfileName(a.profile); err != nil {
		return usage(err)
	}
	a.flags.output = first(a.flags.output, a.current().Output, "table")
	if !slices.Contains(output.Formats, a.flags.output) {
		return usage(fmt.Errorf("--output is one of %s, not %q", strings.Join(output.Formats, ", "), a.flags.output))
	}
	if !slices.Contains([]string{"auto", "on", "off"}, a.flags.color) {
		return usage(fmt.Errorf("--color is auto, on or off, not %q", a.flags.color))
	}
	return nil
}

// moveSettings gives the settings folder its new name. An update and the
// installers try "version" and "completion" of a command that may not stay, so
// those two leave the folder to the command that is there.
func (a *App) moveSettings(c *cobra.Command) {
	for c.HasParent() && c.Parent().HasParent() {
		c = c.Parent()
	}
	if a.Getenv("DATADACK_CONFIG_DIR") != "" || c.Name() == "version" || c.Name() == "completion" {
		return
	}
	dir, moved := auth.MoveDir(a.dir)
	a.dir = dir
	if !moved {
		return
	}
	a.say("Your settings and sign-in are now in %s.", dir)
	// A command of the other name that is older would look in the old folder.
	if a.Executable != nil {
		if exe, err := a.Executable(); err == nil {
			update.MatchOtherName(exe)
		}
	}
}

// current is the profile in use; a new one is empty and not yet saved.
func (a *App) current() *auth.Profile {
	if p := a.cfg.Profiles[a.profile]; p != nil {
		return p
	}
	return &auth.Profile{}
}

func (a *App) endpoint() (string, error) {
	e, err := auth.CheckEndpoint(first(a.flags.endpoint, a.Getenv("DATADACK_ENDPOINT"), a.current().Endpoint, auth.DefaultEndpoint))
	return e, usage(err)
}

func (a *App) newClient(endpoint string) *api.Client {
	c := api.New(endpoint, "datadack-cli/"+a.Version)
	if a.Sleep != nil {
		c.Sleep = a.Sleep
	}
	c.Note = func(s string) { a.say("%s", s) }
	if a.flags.debug {
		c.Debug = func(s string) { a.say("debug: %s", s) }
	}
	return c
}

// connect prepares a signed-in client.
func (a *App) connect() error {
	if a.client != nil {
		return nil
	}
	endpoint, err := a.endpoint()
	if err != nil {
		return err
	}
	var cred auth.Credential
	var cache auth.Store
	// A key in the environment wins, unless --profile asks for a saved one.
	if key := a.Getenv("DATADACK_ACCESS_KEY"); key != "" && !a.profileSet {
		if cred, err = auth.NewAccessKey(key); err != nil {
			return fail(ExitAuth, fmt.Errorf("DATADACK_ACCESS_KEY: %w", err))
		}
	} else {
		cred, cache, err = auth.LoadCredential(a.dir, a.profile, a.cfg.Profiles[a.profile], endpoint)
		if errors.Is(err, auth.ErrNoSecret) {
			return fail(ExitAuth, fmt.Errorf("profile %q is not signed in; run: %s login", a.profile, brand.Binary))
		}
		if err != nil {
			return fail(ExitAuth, err)
		}
	}
	a.use(endpoint, cred, cache)
	return nil
}

func (a *App) use(endpoint string, cred auth.Credential, cache auth.Store) {
	a.hide(cred.Marshal())
	c := a.newClient(endpoint)
	a.session = &auth.Session{Credential: cred, Endpoint: endpoint, Post: c.Post, Cache: cache, OnToken: a.hide,
		Dir: a.dir, Profile: a.profile}
	c.Token = func(ctx context.Context, fresh bool) (string, error) {
		t, err := a.session.Token(ctx, fresh)
		if err != nil {
			return "", a.sessionError(err)
		}
		return t.Value, nil
	}
	a.client = c
}

// sessionError explains why a saved sign-in no longer works.
func (a *App) sessionError(err error) error {
	var ae *api.Error
	if a.session.Credential.Kind() == auth.KindBrowser && errors.As(err, &ae) && ae.Status == http.StatusBadRequest {
		return fail(ExitAuth, fmt.Errorf("your sign-in has ended: %s\nRun: %s login", ae.Message, brand.Binary))
	}
	return signInError(err)
}

func signInError(err error) error {
	var ae *api.Error
	if errors.As(err, &ae) && ae.Status >= 400 && ae.Status < 500 && ae.Status != 429 {
		return fail(ExitAuth, fmt.Errorf("sign-in refused: %w\nThe key may be inactive, expired or deleted. A signing key also needs this computer's clock to be right", err))
	}
	return classify(err)
}

type accountRow struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (a *App) myAccounts(ctx context.Context) ([]accountRow, error) {
	resp, err := a.client.Do(ctx, api.Request{Method: "GET", Path: "/api/v1/org/accounts/me"})
	if err != nil {
		return nil, classify(err)
	}
	var env struct {
		Data json.RawMessage `json:"data"`
	}
	var rows []accountRow
	if err := json.Unmarshal(resp.Raw, &env); err != nil {
		return nil, fail(ExitError, errors.New("could not read your accounts"))
	}
	if json.Unmarshal(env.Data, &rows) != nil {
		var page struct {
			Items []accountRow `json:"items"`
		}
		if err := json.Unmarshal(env.Data, &page); err != nil {
			return nil, fail(ExitError, errors.New("could not read your accounts"))
		}
		rows = page.Items
	}
	return rows, nil
}

// resolveAccount picks the account a command acts in.
func (a *App) resolveAccount(ctx context.Context) (string, error) {
	if a.account != "" {
		return a.account, nil
	}
	set := first(a.flags.account, a.Getenv("DATADACK_ACCOUNT_ID"))
	if set == "" && (a.Getenv("DATADACK_ACCESS_KEY") == "" || a.profileSet) {
		// The profile's account goes with the profile's key, not with a key
		// from the environment.
		set = a.current().AccountID
	}
	if set == "" {
		t, err := a.session.Token(ctx, false)
		if err != nil {
			return "", a.sessionError(err)
		}
		set = t.BoundAccount()
	}
	if set == "" {
		rows, err := a.myAccounts(ctx)
		if err != nil {
			return "", err
		}
		switch len(rows) {
		case 0:
			return "", fail(ExitForbidden, errors.New("you are not a member of any DataDack account"))
		case 1:
			set = rows[0].ID
		default:
			msg := "you belong to several accounts; pass --account-id, or save one with: " + brand.Binary + " configure --account-id ID"
			for _, r := range rows {
				msg += "\n  " + r.ID + "  " + r.Name
			}
			return "", usage(errors.New(msg))
		}
	}
	a.account = set
	return set, nil
}

// print writes a result to stdout.
func (a *App) print(v any, money func(string) catalog.Unit) error {
	if a.flags.query != "" {
		var err error
		if v, err = output.Query(v, a.flags.query); err != nil {
			return usage(err)
		}
	}
	if a.flags.output == "table" {
		rows, ok := v.([]any)
		if m, isMap := v.(map[string]any); isMap && !ok {
			rows, ok = output.Items(m)
		}
		if ok && len(rows) == 0 {
			a.say("Nothing found.")
		}
	}
	return fail(ExitError, output.Render(a.Out, v, output.Options{
		Format: a.flags.output, Columns: a.flags.columns, Money: money, Style: a.outStyle(), Width: a.Width,
		Note: func(s string) { a.say("%s", s) },
	}))
}

func (a *App) ask(prompt string) (string, error) {
	_, _ = fmt.Fprint(a.Err, output.Clean(prompt)+" ")
	line, err := a.reader.ReadString('\n')
	if err != nil && line == "" {
		return "", fail(ExitConfirm, errors.New("no answer"))
	}
	return strings.TrimSpace(line), nil
}

// readAccessKey asks a person for the key's ID and its secret, as the console
// shows them. The secret holds the ID, so stdin needs the secret only.
func (a *App) readAccessKey(flag string) (auth.AccessKey, error) {
	none := auth.AccessKey{}
	id := ""
	if a.Interactive {
		var err error
		if id, err = a.ask("Access key ID:"); err != nil {
			return none, err
		}
		if k, err := auth.NewAccessKey(id); err == nil { // the secret, pasted here
			a.hide(id)
			return k, nil
		}
		if !auth.IsAccessKeyID(id) {
			return none, usage(errors.New("that is not an access key ID: it is sk_ and 7 more characters, shown in the console under Security credentials"))
		}
	}
	s, err := a.readSecret("Secret access key", flag)
	if err != nil {
		return none, err
	}
	k, err := auth.NewAccessKey(s)
	if err != nil {
		return none, usage(err)
	}
	if id != "" && k.ID() != id {
		return none, usage(fmt.Errorf("that secret belongs to the key %s, not to %s", k.ID(), id))
	}
	return k, nil
}

// readSecret reads one secret: a hidden prompt for a person, else stdin.
func (a *App) readSecret(what, flag string) (string, error) {
	var s string
	if a.Interactive {
		_, _ = fmt.Fprint(a.Err, what+": ")
		line, err := a.ReadHidden()
		_, _ = fmt.Fprintln(a.Err)
		if err != nil {
			return "", fail(ExitError, errors.New("could not read the "+what))
		}
		s = line
	} else {
		if err := a.takeStdin(flag); err != nil {
			return "", err
		}
		raw, err := io.ReadAll(io.LimitReader(a.reader, 1<<20))
		if err != nil {
			return "", fail(ExitError, errors.New("could not read the "+what+" from stdin"))
		}
		s = string(raw)
	}
	s = strings.TrimRight(s, "\r\n")
	if s == "" {
		return "", usage(errors.New("no " + what + " given"))
	}
	a.hide(s)
	return s, nil
}

func (a *App) takeStdin(flag string) error {
	if a.stdin != "" {
		return usage(fmt.Errorf("%s and %s both read stdin; use one of them", a.stdin, flag))
	}
	a.stdin = flag
	return nil
}
