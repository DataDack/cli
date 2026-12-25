package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/DataDack/ddack-cli/internal/api"
	"github.com/DataDack/ddack-cli/internal/brand"
	"github.com/DataDack/ddack-cli/internal/catalog"
	"github.com/DataDack/ddack-cli/internal/output"
)

// Tab suggestions. Commands and flags come from the catalogue and need no
// sign-in. Values such as a VM's id are read from the API with the saved key;
// only reads are ever sent, and each module's completions.json says which.

// suggestWithin is how long a tab press may take.
const suggestWithin = 4 * time.Second

// suggestPages is the longest list that is read to its end. Of a longer one,
// such as an account's operations, only the first page is offered.
const suggestPages = 5

const (
	quiet     = cobra.ShellCompDirectiveNoFileComp
	quietKeep = cobra.ShellCompDirectiveNoFileComp | cobra.ShellCompDirectiveKeepOrder
)

type completer = func(*cobra.Command, []string, string) ([]cobra.Completion, cobra.ShellCompDirective)

// hint shows a sentence instead of suggestions.
func hint(format string, args ...any) ([]cobra.Completion, cobra.ShellCompDirective) {
	return cobra.AppendActiveHelp(nil, fmt.Sprintf(format, args...)), quiet
}

// suggestFlags offers a command's flags as soon as its name is typed, the
// required ones first, because a command takes nothing else.
func (a *App) suggestFlags(t *catalog.Tool) completer {
	return func(c *cobra.Command, _ []string, typed string) ([]cobra.Completion, cobra.ShellCompDirective) {
		if typed != "" {
			return nil, quiet
		}
		var required, optional []cobra.Completion
		for _, in := range inputs(t) {
			name := t.Flag(in)
			if catalog.IsSecret(in) {
				name += "-stdin"
			}
			f := c.Flags().Lookup(name)
			if f == nil || (f.Changed && t.Input.Properties[in].Type != "array") {
				continue
			}
			if slices.Contains(t.Input.Required, in) {
				if !f.Changed {
					required = append(required, cobra.CompletionWithDesc("--"+name, a.about(f)))
				}
				continue
			}
			optional = append(optional, cobra.CompletionWithDesc("--"+name, a.about(f)))
		}
		for _, name := range []string{"all", "wait"} {
			if f := c.Flags().Lookup(name); f != nil && !f.Changed {
				optional = append(optional, cobra.CompletionWithDesc("--"+name, a.about(f)))
			}
		}
		return append(required, optional...), quietKeep
	}
}

// brief is a help text cut to its first sentence.
func brief(help string) string {
	if i := strings.Index(help, ". "); i > 0 {
		help = help[:i]
	}
	return label(strings.TrimSuffix(help, "."), 80)
}

// label makes text from the API fit for one line of a terminal.
func label(s string, limit int) string {
	r := []rune(strings.Join(strings.Fields(output.Clean(s)), " "))
	if len(r) > limit {
		return string(r[:limit-1]) + "…"
	}
	return string(r)
}

// suggestValues offers an input's values.
func (a *App) suggestValues(t *catalog.Tool, input string) completer {
	src, how := t.Suggest(input)
	if src == nil {
		switch p := t.Input.Properties[input]; {
		case p.Type == "object", p.Type == "array" && p.Items != nil && p.Items.Type == "object", p.Type == "":
			return nil // these take file://PATH, so the shell's files are right
		}
		return cobra.NoFileCompletions
	}
	return func(c *cobra.Command, _ []string, word string) ([]cobra.Completion, cobra.ShellCompDirective) {
		given := func(in string) string {
			f := c.Flags().Lookup(t.Flag(in))
			if f == nil || !f.Changed {
				return ""
			}
			return f.Value.String()
		}
		args := map[string]any{}
		for to, from := range how.With {
			if v := given(from); v != "" {
				args[to] = v
			} else if slices.Contains(src.Tool.Input.Required, to) {
				return hint("Give --%s first to see suggestions here.", t.Flag(from))
			}
		}
		match := map[string]string{}
		for field, from := range how.Match {
			if v := given(from); v != "" {
				match[field] = v
			}
		}
		var already []string
		if f := c.Flags().Lookup(t.Flag(input)); f != nil && t.Input.Properties[input].Type == "array" {
			already, _ = c.Flags().GetStringArray(f.Name)
		}
		return a.suggest(c, src, args, match, already, word)
	}
}

// usable is a value that is safe to put on a command line unquoted. The values
// come from the API, so one that is not is left out.
var usable = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@+-]*$`)

// uuidStart is a word that is on its way to be a UUID, so those are offered.
var uuidStart = regexp.MustCompile(`^[0-9a-f]`)

// suggest lists a source's values. A tab press never prompts and never fails:
// it says in one line why there is nothing to show.
func (a *App) suggest(c *cobra.Command, src *catalog.SuggestionSource, args map[string]any, match map[string]string, already []string, word string) ([]cobra.Completion, cobra.ShellCompDirective) {
	a.profileSet = c.Flags().Changed("profile")
	if err := a.settings(); err != nil {
		return hint("The settings could not be read.")
	}
	parent := c.Context()
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, suggestWithin)
	defer cancel()
	// The values typed before may be numbers too.
	find := a.lookup(ctx)
	var err error
	for k, v := range args {
		if s, ok := v.(string); ok && err == nil {
			args[k], err = find.uuid("", "", s)
		}
	}
	for k, v := range match {
		if err == nil {
			match[k], err = find.uuid("", "", v)
		}
	}
	var rows []map[string]any
	if err == nil {
		rows, err = a.sourceRows(ctx, src, args, false)
	}
	if err != nil {
		var x *Exit
		switch {
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			return hint("DataDack did not answer in time.")
		case errors.As(err, &x) && x.Code == ExitAuth:
			return hint("Sign in to see suggestions: %s login", brand.Binary)
		case errors.As(err, &x) && x.Code == ExitForbidden:
			return hint("This key may not list these.")
		case errors.As(err, &x) && x.Code == ExitUsage:
			return hint("You belong to several accounts; add --account-id to see suggestions.")
		}
		return hint("The suggestions could not be loaded.")
	}
	var out []cobra.Completion
	seen := map[string]bool{}
	for _, row := range rows {
		id := field(row, src.ID)
		used := slices.Contains(already, id)
		if n := catalog.SerialOf(row, src.Serial); n != "" {
			used = used || slices.Contains(already, n)
			if !uuidStart.MatchString(word) {
				id = n
			}
		}
		if !usable.MatchString(id) || seen[id] || used || !matches(row, match) {
			continue
		}
		seen[id] = true
		var words []string
		for _, l := range src.Label {
			if v := field(row, l); v != "" {
				words = append(words, v)
			}
		}
		out = append(out, cobra.CompletionWithDesc(id, label(strings.Join(words, ", "), 60)))
	}
	if len(out) == 0 {
		return hint("Nothing to suggest: this account has none.")
	}
	return out, quietKeep
}

func matches(row map[string]any, want map[string]string) bool {
	for f, v := range want {
		if field(row, f) != v {
			return false
		}
	}
	return true
}

func field(row map[string]any, name string) string {
	if rest, ok := strings.CutPrefix(name, "parent."); ok {
		p, _ := row["parent"].(map[string]any)
		return field(p, rest)
	}
	switch v := row[name].(type) {
	case string:
		return v
	case json.Number:
		return v.String()
	}
	return ""
}

// sourceRows reads the list behind a source. every insists on all its pages;
// without it a long list may be cut.
func (a *App) sourceRows(ctx context.Context, src *catalog.SuggestionSource, args map[string]any, every bool) ([]map[string]any, error) {
	if err := a.connect(); err != nil {
		return nil, err
	}
	t, account := src.Tool, ""
	if t.Account && src != catalog.AccountSource() {
		var err error
		if account, err = a.resolveAccount(ctx); err != nil {
			return nil, err
		}
		args["account_id"] = account
	}
	if _, has := t.Input.Properties["limit"]; has {
		args["limit"] = json.Number("100")
	}
	r, err := catalog.Build(t.Request, args)
	if err != nil {
		return nil, err
	}
	req := api.Request{Method: r.Method, Path: r.Path, Headers: r.Headers, Account: account}
	resp, err := a.client.Do(ctx, req)
	if err != nil {
		return nil, classify(err)
	}
	out := catalog.Decode(resp.Status, resp.Raw, r.Pick)
	if t.Pages != nil && (every || resp.Meta.Pages <= suggestPages) {
		all, err := a.rest(ctx, t, req, r.Pick, resp, out)
		switch {
		case err == nil:
			out = all
		case every:
			return nil, err
		} // else the first page is worth showing on its own
	}
	var outer []any
	if m, ok := out.(map[string]any); ok && src.Rows != "" && t.Pages == nil {
		outer = []any{m} // one thing holding the rows, not a list of them
	} else if outer, ok = rowsOf(t, out); !ok {
		return nil, fail(ExitError, errors.New("not a list"))
	}
	var rows []map[string]any
	for _, o := range outer {
		m, ok := o.(map[string]any)
		if !ok {
			continue
		}
		if src.Rows == "" {
			rows = append(rows, m)
			continue
		}
		inner, _ := m[src.Rows].([]any)
		for _, i := range inner {
			if im, ok := i.(map[string]any); ok {
				im["parent"] = m
				rows = append(rows, im)
			}
		}
	}
	return rows, nil
}

// suggestAccounts and suggestProfiles serve the global flags.
func (a *App) suggestAccounts(c *cobra.Command, _ []string, _ string) ([]cobra.Completion, cobra.ShellCompDirective) {
	src := catalog.AccountSource()
	if src == nil {
		return nil, quiet
	}
	return a.suggest(c, src, map[string]any{}, nil, nil, "")
}

func (a *App) suggestProfiles(*cobra.Command, []string, string) ([]cobra.Completion, cobra.ShellCompDirective) {
	if err := a.settings(); err != nil {
		return nil, quiet
	}
	var out []cobra.Completion
	for name := range a.cfg.Profiles {
		out = append(out, name)
	}
	slices.Sort(out)
	return out, quiet
}
