package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/DataDack/cli/internal/auth"
	"github.com/DataDack/cli/internal/brand"
	"github.com/DataDack/cli/internal/update"
)

const (
	changelog     = "https://docs.datadack.cloud/cli/changelog/"
	updateFile    = "update.json"
	updateEvery   = 24 * time.Hour
	firstToUpdate = "0.2.0" // the first version with this command

	autoOn     = "on"
	autoNotify = "notify"
	autoOff    = "off"
)

var autoModes = []string{autoOn, autoNotify, autoOff}

// updateState is update.json: what the background check found.
type updateState struct {
	Checked time.Time `json:"checked,omitzero"`
	Told    time.Time `json:"told,omitzero"`
	Latest  string    `json:"latest,omitempty"`
	// Updated is a version put in place in the background and not yet told.
	Updated string `json:"updated,omitempty"`
}

func (a *App) updateState() updateState {
	var s updateState
	if raw, err := os.ReadFile(filepath.Join(a.dir, updateFile)); err == nil {
		_ = json.Unmarshal(raw, &s) // a broken file only means a check too many
	}
	return s
}

// autoUpdate is what to do about new versions without being asked.
func (a *App) autoUpdate() string {
	mode := first(a.Getenv("DATADACK_AUTO_UPDATE"), a.cfg.AutoUpdate, autoOn)
	if !slices.Contains(autoModes, mode) {
		return autoOff
	}
	return mode
}

func (a *App) releases() update.Source {
	return update.Source{URL: cmp.Or(a.Releases, update.Releases), Agent: "datadack-cli/" + a.Version}
}

// shareDir is where install.sh puts the manual pages and bash suggestions.
func (a *App) shareDir() string {
	if runtime.GOOS == "windows" {
		return ""
	}
	if os.Geteuid() == 0 {
		return "/usr/local/share"
	}
	if d := a.Getenv("XDG_DATA_HOME"); d != "" {
		return d
	}
	home := a.Getenv("HOME")
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".local", "share")
}

// takeNewName moves a command installed as datadack to its new name.
func (a *App) takeNewName(ctx context.Context) error {
	exe, err := a.Executable()
	if err != nil {
		return err
	}
	done, err := update.TakeNewName(ctx, exe, a.shareDir())
	if errors.Is(err, fs.ErrPermission) {
		return a.mayNotChange(exe)
	}
	if done {
		a.say("The command is now called %s. The old name, %s, still works.", brand.Binary, brand.OldBinary)
	}
	return err
}

func (a *App) mayNotChange(exe string) error {
	msg := fmt.Sprintf("you may not change %s", exe)
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		msg += "\nIf it was installed for everyone, run: sudo " + filepath.Base(exe) + " update"
	}
	return errors.New(msg)
}

func (a *App) install(ctx context.Context, r update.Release) error {
	exe, err := a.Executable()
	if err != nil {
		return err
	}
	err = a.releases().Install(ctx, r, exe, a.shareDir())
	if errors.Is(err, fs.ErrPermission) {
		return a.mayNotChange(exe)
	}
	return err
}

// updateError gives an update's error its exit code.
func updateError(err error) error {
	switch {
	case errors.Is(err, update.ErrNoRelease):
		return fail(ExitNotFound, errors.New("there is no such version\n\nAll versions are on "+update.Releases))
	case errors.Is(err, update.ErrUnreachable):
		return fail(ExitUnavailable, err)
	}
	return fail(ExitError, err)
}

func (a *App) updateCmd() *cobra.Command {
	var check, background bool
	var version, auto string
	c := &cobra.Command{
		Use: "update", GroupID: "setup", Args: cobra.NoArgs,
		Short: "Update this CLI, or choose how it updates itself",
		Long: `Update this CLI to the latest version. The download is checked before it replaces the old version, and your settings and sign-in stay.

The CLI also updates itself. When you use it in a terminal, it looks for a new version once a day, in the background, and installs it. It never does this in CI, or while the output goes to a file or another program.

With --auto notify it only tells you about a new version, and with --auto off it does not look for one. Choosing a version with --version also turns --auto on into notify, so that the version stays.`,
		Example: named(`Update to the latest version:
  {cmd} update

See if there is a new version, without installing it:
  {cmd} update --check

Install one version and stay on it:
  {cmd} update --version 1.2.0

Be told about new versions instead of getting them:
  {cmd} update --auto notify

Turn automatic updates on again:
  {cmd} update --auto on`),
		RunE: func(c *cobra.Command, _ []string) error {
			if background {
				a.updateInBackground(c.Context())
				return nil
			}
			f := c.Flags()
			if f.Changed("auto") {
				if check || f.Changed("version") {
					return usage(errors.New("--auto only saves the setting; use it without --check and --version"))
				}
				return a.saveAutoUpdate(auto)
			}
			version = strings.TrimPrefix(version, "v")
			if f.Changed("version") && !update.Valid(version) {
				return usage(errors.New("--version is a version such as 1.2.0"))
			}
			if check && version != "" {
				return usage(errors.New("choose one of --check and --version"))
			}
			return a.update(c.Context(), version, check)
		},
	}
	c.Flags().BoolVar(&check, "check", false, "say if there is a new version, without installing it")
	c.Flags().StringVar(&version, "version", "", "install this version, older or newer, such as 1.2.0")
	c.Flags().StringVar(&auto, "auto", "", "save what to do about new versions: on installs them, notify only tells you, off does not look (env DATADACK_AUTO_UPDATE)")
	c.Flags().BoolVar(&background, "background", false, "used by the CLI itself")
	_ = c.Flags().MarkHidden("background")
	_ = c.RegisterFlagCompletionFunc("auto", cobra.FixedCompletions(autoModes, cobra.ShellCompDirectiveNoFileComp))
	_ = c.RegisterFlagCompletionFunc("version", cobra.NoFileCompletions)
	return c
}

func (a *App) saveAutoUpdate(mode string) error {
	if !slices.Contains(autoModes, mode) {
		return usage(fmt.Errorf("--auto is one of %s, not %q", strings.Join(autoModes, ", "), mode))
	}
	a.cfg.AutoUpdate = mode
	if err := a.cfg.Save(a.dir); err != nil {
		return fail(ExitError, err)
	}
	switch mode {
	case autoOn:
		a.say("New versions are installed automatically.")
	case autoNotify:
		a.say("You are told about new versions. To install one, run: %s update", brand.Binary)
	case autoOff:
		a.say("The CLI does not look for new versions. To update, run: %s update", brand.Binary)
	}
	if env := a.Getenv("DATADACK_AUTO_UPDATE"); env != "" && env != mode {
		a.say("DATADACK_AUTO_UPDATE is set to %q and wins over this.", env)
	}
	return nil
}

func (a *App) update(ctx context.Context, version string, check bool) error {
	if !check {
		if err := a.takeNewName(ctx); err != nil {
			return fail(ExitError, err)
		}
	}
	r, err := a.releases().Find(ctx, version)
	if err != nil {
		return updateError(err)
	}
	newer := update.Newer(r.Version, a.Version)
	if check {
		if a.flags.output != "table" {
			return a.print(map[string]any{"version": a.Version, "latest": r.Version, "update_available": newer}, nil)
		}
		msg := fmt.Sprintf("DataDack CLI %s is the latest version.\n", a.Version)
		if newer {
			msg = fmt.Sprintf("DataDack CLI %s is available. You have %s.\n\nTo install it:\n  %s update\n\nWhat is new:\n  %s\n",
				r.Version, a.Version, brand.Binary, changelog)
		} else if r.Version != a.Version {
			msg = fmt.Sprintf("You have DataDack CLI %s. The latest release is %s.\n", a.Version, r.Version)
		}
		_, err := io.WriteString(a.Out, msg)
		return fail(ExitError, err)
	}
	if r.Version == a.Version || version == "" && !newer {
		a.say("DataDack CLI %s is already installed.", a.Version)
	} else {
		a.say("Updating DataDack CLI %s to %s ...", a.Version, r.Version)
		if err := a.install(ctx, r); err != nil {
			return updateError(err)
		}
		a.say("Done. What is new: %s", changelog)
		if update.Newer(firstToUpdate, r.Version) {
			a.say("Version %s has no update command. To leave it, run the install line from https://docs.datadack.cloud/cli/install/", r.Version)
		}
	}
	// A chosen version stays until the person says otherwise.
	if version != "" && first(a.cfg.AutoUpdate, autoOn) == autoOn {
		a.cfg.AutoUpdate = autoNotify
		if err := a.cfg.Save(a.dir); err != nil {
			return fail(ExitError, err)
		}
		a.say("Automatic updates are off, so this version stays. To turn them on: %s update --auto on", brand.Binary)
	}
	return nil
}

// updateInBackground has nobody to talk to: the next command says what it did.
func (a *App) updateInBackground(ctx context.Context) {
	mode := a.autoUpdate()
	if mode == autoOff {
		return
	}
	r, err := a.releases().Find(ctx, "")
	if err != nil {
		return // tomorrow again
	}
	s := a.updateState()
	s.Latest = r.Version
	if mode == autoOn && update.Released(a.Version) && update.Newer(r.Version, a.Version) && a.install(ctx, r) == nil {
		s.Updated = r.Version
	}
	_ = auth.SaveJSON(a.dir, updateFile, s)
}

// afterCommand tells a person about a new version and starts the daily check.
// It never delays or fails a command, and never runs where nobody is looking.
func (a *App) afterCommand(c *cobra.Command) {
	if a.Detach == nil || a.cfg == nil || !a.Interactive || a.Width == 0 || a.Getenv("CI") != "" ||
		!update.Released(a.Version) || c == nil || c.Name() == "update" && c.Parent() == c.Root() {
		return
	}
	// When it may not be changed, "datadack update" says what to do.
	_ = a.takeNewName(context.WithoutCancel(c.Context()))
	mode := a.autoUpdate()
	if mode == autoOff {
		return
	}
	now := time.Now()
	past := func(t time.Time) bool { return t.After(now) || now.Sub(t) >= updateEvery }
	s := a.updateState()
	was := s
	note := ""
	if s.Updated == a.Version {
		note = fmt.Sprintf("DataDack CLI was updated to %s. What is new: %s", a.Version, changelog)
		s.Updated = ""
	} else if update.Newer(s.Latest, a.Version) && past(s.Told) {
		note = fmt.Sprintf("DataDack CLI %s is available. To install it, run: %s update", s.Latest, brand.Binary)
		s.Told = now
	}
	due := past(s.Checked)
	if due {
		s.Checked = now
	}
	// Without a note of it, the check and the message would come every time.
	if s == was || auth.SaveJSON(a.dir, updateFile, s) != nil {
		return
	}
	if note != "" {
		_, _ = io.WriteString(a.Err, "\n"+a.colours(a.ErrTerminal).Dim(a.safe(note))+"\n")
	}
	if due {
		if exe, err := a.Executable(); err == nil {
			_ = a.Detach(exe, "update", "--background")
		}
	}
}
