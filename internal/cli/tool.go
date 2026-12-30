package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/DataDack/cli/internal/api"
	"github.com/DataDack/cli/internal/catalog"
	"github.com/DataDack/cli/internal/output"
)

func (a *App) groupCmd(g *catalog.Group) *cobra.Command {
	c := &cobra.Command{
		Use: g.Name, GroupID: "services", Short: g.Title,
		Args: cobra.ArbitraryArgs, RunE: a.onlyHelp,
		SuggestionsMinimumDistance: 2,
	}
	var subs []*cobra.Command
	for i := range g.Tools {
		if g.Tools[i].Supported() {
			subs = append(subs, a.toolCmd(&g.Tools[i]))
		}
	}
	slices.SortStableFunc(subs, func(x, y *cobra.Command) int {
		_, i := g.Section(x.Name())
		_, j := g.Section(y.Name())
		return i - j
	})
	c.AddCommand(subs...)
	return c
}

// call is one run of a catalogue command.
type call struct {
	t           *catalog.Tool
	input       string
	all, wait   bool
	waitTimeout time.Duration
	idemKey     string
}

func (a *App) toolCmd(t *catalog.Tool) *cobra.Command {
	k := &call{t: t}
	c := &cobra.Command{
		Use: t.Command(), Short: t.Short(),
		Args: func(c *cobra.Command, args []string) error {
			if len(args) > 0 {
				return misuse(c, fmt.Errorf("%s takes options only, not %q", t.Command(), args[0]))
			}
			return nil
		},
		RunE:              func(c *cobra.Command, _ []string) error { return a.runTool(c, k) },
		ValidArgsFunction: a.suggestFlags(t),
	}
	a.tools[c] = t
	f := c.Flags()
	f.SortFlags = false // required ones first, as added
	all := inputs(t)
	slices.SortStableFunc(all, func(x, y string) int {
		a, b := slices.Contains(t.Input.Required, x), slices.Contains(t.Input.Required, y)
		switch {
		case a && !b:
			return -1
		case b && !a:
			return 1
		}
		return 0
	})
	for _, in := range all {
		p, name := t.Input.Properties[in], t.Flag(in)
		if catalog.IsSecret(in) {
			f.Bool(name+"-stdin", false, "")
			continue
		}
		switch {
		case p.Type == "boolean":
			f.Bool(name, false, "")
		case p.Type == "integer":
			f.Int64(name, 0, "")
		case p.Type == "number":
			f.Float64(name, 0, "")
		case p.Type == "array" && (p.Items == nil || p.Items.Type != "object"):
			f.StringArray(name, nil, "")
		default:
			f.String(name, "", "")
		}
		if len(p.Enum) > 0 {
			_ = c.RegisterFlagCompletionFunc(name, cobra.FixedCompletions(enum(p), cobra.ShellCompDirectiveNoFileComp))
		} else if s := a.suggestValues(t, in); s != nil && p.Type != "boolean" {
			_ = c.RegisterFlagCompletionFunc(name, s)
		}
	}
	f.StringVar(&k.input, "input", "", "read the options from a JSON file, or - for stdin; options on the command line win")
	if t.Pages != nil {
		f.BoolVar(&k.all, "all", false, "fetch every page")
	}
	if !t.ReadOnly {
		f.BoolVar(&k.wait, "wait", false, "wait until the work has finished")
		f.DurationVar(&k.waitTimeout, "wait-timeout", 15*time.Minute, "how long --wait waits, such as 90s or 15m (default 15m)")
		f.StringVar(&k.idemKey, "idempotency-key", "", "reuse a key to repeat a request safely, where the API supports it")
	}
	return c
}

// explainFlags writes what a command's options are for. It is done only for the
// command it is needed for: there are 900, and every run makes them all.
func explainFlags(c *cobra.Command, t *catalog.Tool) {
	for _, in := range inputs(t) {
		p, name := t.Input.Properties[in], t.Flag(in)
		must := "" // first, because a narrow terminal cuts the end off
		if slices.Contains(t.Input.Required, in) {
			must = "(required) "
		}
		help := strings.ReplaceAll(t.InputHelp(in), "`", "")
		if len(p.Enum) > 0 {
			help = strings.TrimSpace(help + " One of: " + strings.Join(enum(p), ", ") + ".")
		}
		switch {
		case catalog.IsSecret(in):
			name += "-stdin"
			must += "read it from a hidden prompt or stdin. "
		case p.Type == "array" && p.Items != nil && p.Items.Type == "object":
			must += "JSON list, or file://PATH. "
		case p.Type == "array":
			must += "repeat for more than one. "
		case !slices.Contains([]string{"boolean", "integer", "number", "string"}, p.Type):
			must += "JSON, or file://PATH. "
		}
		c.Flags().Lookup(name).Usage = strings.TrimSpace(must + help)
	}
}

func inputs(t *catalog.Tool) []string {
	out := make([]string, 0, len(t.Input.Properties))
	for in := range t.Input.Properties {
		if in != "account_id" { // that is the global --account-id
			out = append(out, in)
		}
	}
	sort.Strings(out)
	return out
}

func enum(p catalog.Property) []string {
	out := make([]string, len(p.Enum))
	for i, e := range p.Enum {
		out[i] = fmt.Sprint(e)
	}
	return out
}

func decode(raw []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("more than one JSON value")
	}
	return v, nil
}

// value reads file://PATH, or returns the text itself.
func value(s string) (string, error) {
	p, ok := strings.CutPrefix(s, "file://")
	if !ok {
		return s, nil
	}
	raw, err := os.ReadFile(p)
	return string(raw), err
}

// inputFile reads --input into args.
func (a *App) inputFile(k *call, args map[string]any) error {
	var raw []byte
	var err error
	if k.input == "-" {
		if err := a.takeStdin("--input -"); err != nil {
			return err
		}
		raw, err = io.ReadAll(a.reader)
	} else {
		raw, err = os.ReadFile(k.input)
	}
	if err != nil {
		return fmt.Errorf("--input: %w", err)
	}
	v, err := decode(raw)
	m, ok := v.(map[string]any)
	if err != nil || !ok {
		return errors.New("--input must hold one JSON object")
	}
	for key, val := range m {
		if key == "account_id" {
			return errors.New("--input: use --account-id for the account")
		}
		if _, known := k.t.Input.Properties[key]; !known {
			return fmt.Errorf("--input: %q is not an input of this command (it takes: %s)", key, strings.Join(inputs(k.t), ", "))
		}
		if s, isText := val.(string); isText && catalog.IsSecret(key) {
			a.hide(s)
		}
		args[key] = val
	}
	return nil
}

// arguments collects a command's inputs from --input, flags and secrets, and
// checks them. Nothing has been sent yet.
func (a *App) arguments(fs *pflag.FlagSet, k *call) (map[string]any, error) {
	t, args := k.t, map[string]any{}
	if k.input != "" {
		if err := a.inputFile(k, args); err != nil {
			return nil, err
		}
	}
	for _, in := range inputs(t) {
		p, name := t.Input.Properties[in], t.Flag(in)
		if catalog.IsSecret(in) {
			want, _ := fs.GetBool(name + "-stdin")
			if !want && (args[in] != nil || !slices.Contains(t.Input.Required, in) || !a.Interactive) {
				continue
			}
			s, err := a.readSecret(strings.ReplaceAll(in, "_", " "), "--"+name+"-stdin")
			if err != nil {
				return nil, err
			}
			args[in] = s
			if p.Type == "object" {
				if args[in], err = decode([]byte(s)); err != nil {
					return nil, fmt.Errorf("%s must be a JSON object", in)
				}
			}
			continue
		}
		if fs.Changed(name) {
			v, err := flagValue(fs, p, name)
			if err != nil {
				return nil, err
			}
			args[in] = v
		}
	}
	var missing []string
	for _, r := range t.Input.Required {
		if v := args[r]; r != "account_id" && (v == nil || v == "") {
			flag := "--" + t.Flag(r)
			if catalog.IsSecret(r) {
				flag += "-stdin"
			}
			missing = append(missing, flag)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return nil, errors.New("these options are required: " + strings.Join(missing, ", "))
	}
	for in, v := range args {
		p := t.Input.Properties[in]
		if s, ok := v.(string); ok && len(p.Enum) > 0 && !slices.Contains(enum(p), s) {
			return nil, fmt.Errorf("--%s is one of: %s", t.Flag(in), strings.Join(enum(p), ", "))
		}
	}
	return args, nil
}

func flagValue(fs *pflag.FlagSet, p catalog.Property, name string) (any, error) {
	switch {
	case p.Type == "boolean":
		return fs.GetBool(name)
	case p.Type == "integer":
		n, err := fs.GetInt64(name)
		return json.Number(strconv.FormatInt(n, 10)), err
	case p.Type == "number":
		return fs.GetFloat64(name)
	case p.Type == "array" && (p.Items == nil || p.Items.Type != "object"):
		list, err := fs.GetStringArray(name)
		if err != nil {
			return nil, err
		}
		out := make([]any, 0, len(list))
		for _, s := range list {
			switch {
			case s == "": // --flag= sends an empty list
			case p.Items != nil && p.Items.Type == "integer":
				if _, err := strconv.ParseInt(s, 10, 64); err != nil {
					return nil, fmt.Errorf("--%s: %q is not a whole number", name, s)
				}
				out = append(out, json.Number(s))
			default:
				out = append(out, s)
			}
		}
		return out, nil
	}
	s, err := fs.GetString(name)
	if err != nil {
		return nil, err
	}
	if s, err = value(s); err != nil {
		return nil, fmt.Errorf("--%s: %w", name, err)
	}
	if p.Type == "string" {
		return s, nil
	}
	v, err := decode([]byte(s))
	_, isMap := v.(map[string]any)
	_, isArr := v.([]any)
	if err != nil || (p.Type == "object" && !isMap) || (p.Type == "array" && !isArr) {
		return nil, fmt.Errorf("--%s must be a JSON %s", name, first(p.Type, "value"))
	}
	return v, nil
}

func (a *App) runTool(c *cobra.Command, k *call) error {
	ctx, t := c.Context(), k.t
	args, err := a.arguments(c.Flags(), k)
	if err != nil {
		var x *Exit
		if errors.As(err, &x) {
			return err
		}
		return misuse(c, err)
	}
	// Refuse before signing in or sending anything.
	needsAnswer := t.NeedsTypedConfirm() || t.PaidNote() != ""
	if needsAnswer && !a.flags.yes && !a.Interactive {
		why := "charges your wallet"
		if t.NeedsTypedConfirm() {
			why = "cannot be undone"
		}
		return fail(ExitConfirm, fmt.Errorf("%s %s, and there is no terminal to confirm on; add --yes to run it", t.Command(), why))
	}
	if err := a.connect(); err != nil {
		return err
	}
	account := ""
	if t.Account {
		if account, err = a.resolveAccount(ctx); err != nil {
			return err
		}
		// A path that names the account gets the one the call acts in.
		args["account_id"] = account
	}
	typed := args // what the person wrote, to ask about it in the same words
	if args, err = a.lookup(ctx).inputs(t, args); err != nil {
		return err
	}
	if t.KeyInBody {
		if k.idemKey == "" {
			k.idemKey = api.NewIdempotencyKey()
		}
		args["idempotency_key"] = k.idemKey
	}
	r, err := catalog.Build(t.Request, args)
	if err != nil {
		return usage(err)
	}
	if needsAnswer && !a.flags.yes {
		if err := a.confirm(ctx, t, typed, args, account); err != nil {
			return err
		}
	}
	req := api.Request{Method: r.Method, Path: r.Path, Headers: r.Headers, Body: r.Body, Account: account, Write: !t.ReadOnly}
	if req.Write {
		req.SafeToRetry = account != "" && (t.KeyInBody || catalog.HonoursIdempotency(r.Method, r.Path))
		req.IdempotencyKey = k.idemKey
		if req.SafeToRetry && k.idemKey == "" {
			// Made here, so that explain can print it.
			req.IdempotencyKey = api.NewIdempotencyKey()
		}
	}
	resp, err := a.client.Do(ctx, req)
	if err != nil {
		return explain(err, req)
	}
	for _, w := range resp.Meta.Warnings {
		a.say("Warning: %s", w)
	}
	out := catalog.Decode(resp.Status, resp.Raw, r.Pick)
	if k.all {
		if out, err = a.rest(ctx, t, req, r.Pick, resp, out); err != nil {
			return err
		}
	} else if rows, ok := rowsOf(t, out); t.Pages != nil && ok && nextPage(t, resp.Meta, out, len(rows), url.Values{}) {
		more := "More results are available"
		if resp.Meta.Total > 0 && resp.Meta.Pages > 0 {
			more = fmt.Sprintf("Showing page %d of %d (%d in total)", max(resp.Meta.Page, 1), resp.Meta.Pages, resp.Meta.Total)
		}
		a.say("%s; add --all for everything.", more)
	}
	if t.Pages != nil && t.Pages.Rows+t.Pages.Inside != "" && a.flags.output == "table" && a.flags.query == "" {
		if rows, ok := rowsOf(t, out); ok {
			out = inside(t, rows)
		}
	}
	if k.wait {
		final, werr := a.waitDone(ctx, k, args, account, out)
		if werr != nil {
			// The write itself worked: still print what it answered, because
			// it holds the new resource's id.
			_ = a.print(a.readable(out, serialPrefix(t, args, out)), t.Money)
			return werr
		}
		out = final
	}
	return a.print(a.readable(out, serialPrefix(t, args, out)), t.Money)
}

// explain says what to do after a write whose outcome is unknown.
func explain(err error, req api.Request) error {
	var ne *api.NetworkError
	var ae *api.Error
	out := classify(err)
	if (!errors.As(err, &ne) || !ne.Unsure) && (!errors.As(err, &ae) || !ae.Unsure) {
		return out
	}
	msg := "It is not known whether the request took effect. Check the resource before running this again"
	if req.SafeToRetry {
		msg = "It is not known whether the request took effect. To repeat it safely, add: --idempotency-key " + req.IdempotencyKey
	}
	var x *Exit
	if errors.As(out, &x) {
		return fail(x.Code, fmt.Errorf("%w\n%s", err, msg))
	}
	return out
}

// target is what a command acts on: the last id in its URL.
func target(t *catalog.Tool, args map[string]any) string {
	parts := strings.Split(t.Request.URL, "/")
	for i := len(parts) - 1; i >= 0; i-- {
		name, ok := strings.CutPrefix(parts[i], "{")
		if !ok || name == "account_id}" {
			continue
		}
		if s, isText := args[strings.TrimSuffix(name, "}")].(string); isText && s != "" {
			return s
		}
	}
	return t.Command()
}

func (a *App) confirm(ctx context.Context, t *catalog.Tool, typed, args map[string]any, account string) error {
	a.say("%s", t.Short())
	if account != "" {
		a.say("Account: %s", account)
	}
	if n := t.PaidNote(); n != "" {
		a.say("%s", n)
	}
	if t.Name == "create-vm" {
		a.quote(ctx, args, account)
	}
	refused := fail(ExitConfirm, errors.New("not confirmed; nothing was changed"))
	if t.NeedsTypedConfirm() {
		want := target(t, typed)
		ans, err := a.ask(fmt.Sprintf("This cannot be undone. Type %s to confirm:", want))
		if err != nil {
			return err
		}
		if ans != want {
			return refused
		}
		return nil
	}
	ans, err := a.ask("Continue? [y/N]")
	if err != nil {
		return err
	}
	if !yes(ans) {
		return refused
	}
	return nil
}

func yes(s string) bool { s = strings.ToLower(s); return s == "y" || s == "yes" }

// quote shows the price of a new VM. It is a help, not a gate: when it cannot
// be fetched the question is still asked.
func (a *App) quote(ctx context.Context, args map[string]any, account string) {
	est := catalog.Lookup("estimate-vm-cost")
	if est == nil {
		return
	}
	r, err := catalog.Build(est.Request, args)
	if err != nil {
		return
	}
	resp, err := a.client.Do(ctx, api.Request{Method: r.Method, Path: r.Path, Account: account})
	if err != nil {
		a.say("The price could not be fetched: %s", err.Error())
		return
	}
	m, _ := catalog.Decode(resp.Status, resp.Raw, r.Pick).(map[string]any)
	if _, ok := m["total"].(json.Number); !ok {
		a.say("The price could not be read.")
		return
	}
	inr := func(k string) string {
		n, ok := m[k].(json.Number)
		if !ok {
			return "?"
		}
		return output.INR(n, catalog.Rupees)
	}
	a.say("Machine type: %s + GST %s = %s, billed %s.", inr("base"), inr("gst"), inr("total"), fmt.Sprint(m["cycle"]))
	if _, ok := m["due_now"].(json.Number); ok {
		a.say("Due now for the rest of this month: %s.", inr("due_now"))
	}
	// The estimate API reads only the machine type and the cycle.
	a.say("A larger boot disk and a static IP cost extra and are not in this price.")
}

const maxPages = 10000

// rowsOf finds the rows in what a command answered.
func rowsOf(t *catalog.Tool, v any) ([]any, bool) {
	if l, ok := v.([]any); ok {
		return l, true
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, false
	}
	if t.Pages != nil && t.Pages.Rows != "" {
		l, ok := m[t.Pages.Rows].([]any)
		return l, ok
	}
	return output.Items(m)
}

// inside takes rows out of the field that wraps them, and keeps their id.
func inside(t *catalog.Tool, rows []any) []any {
	if t.Pages == nil || t.Pages.Inside == "" {
		return rows
	}
	out := make([]any, len(rows))
	for i, r := range rows {
		out[i] = r
		outer, _ := r.(map[string]any)
		if in, ok := outer[t.Pages.Inside].(map[string]any); ok {
			flat := maps.Clone(in)
			flat["id"] = outer["id"]
			out[i] = flat
		}
	}
	return out
}

// nextPage sets the query for the page after an answer, and reports whether
// there is one. had is how many rows have been read so far.
func nextPage(t *catalog.Tool, meta api.Meta, answer any, had int, q url.Values) bool {
	body, _ := answer.(map[string]any)
	number := func(field string) int {
		n, _ := body[field].(json.Number)
		i, _ := n.Int64()
		return int(i)
	}
	switch {
	case t.Pages.Style == "cursor" && meta.NextCursor != "":
		q.Set(t.Pages.Input, meta.NextCursor)
	case len(t.Pages.Next) > 0:
		for param, field := range t.Pages.Next {
			v, _ := body[field].(string)
			if v == "" {
				return false
			}
			q.Set(param, v)
		}
	case t.Pages.Style == "offset":
		if number("total") <= had {
			return false
		}
		q.Set(t.Pages.Input, strconv.Itoa(had))
	case meta.Pages > max(meta.Page, 1):
		q.Set("page", strconv.Itoa(max(meta.Page, 1)+1))
	case meta.Pages == 0 && number("page") > 0 && number("total") > had: // in the answer, not in the envelope
		q.Set(t.Pages.Input, strconv.Itoa(number("page")+1))
	default:
		return false
	}
	return true
}

// rest fetches the pages after the first and joins the rows.
func (a *App) rest(ctx context.Context, t *catalog.Tool, req api.Request, pick string, resp *api.Response, firstPage any) (any, error) {
	rows, ok := rowsOf(t, firstPage)
	if !ok {
		return firstPage, nil // not a list: there is nothing to join
	}
	seen, answer := map[string]bool{}, firstPage
	for range maxPages {
		u, err := url.Parse(req.Path)
		if err != nil {
			return nil, fail(ExitError, err)
		}
		q := u.Query()
		if !nextPage(t, resp.Meta, answer, len(rows), q) {
			return rows, nil
		}
		u.RawQuery = q.Encode()
		if seen[u.RawQuery] {
			return nil, fail(ExitError, errors.New("the API answered the same page twice; --all is not supported for this list"))
		}
		seen[u.RawQuery] = true
		next := req
		next.Path = u.RequestURI()
		if resp, err = a.client.Do(ctx, next); err != nil {
			return nil, classify(err)
		}
		answer = catalog.Decode(resp.Status, resp.Raw, pick)
		more, ok := rowsOf(t, answer)
		if !ok {
			return nil, fail(ExitError, errors.New("a later page was not a list"))
		}
		if len(more) == 0 {
			return rows, nil
		}
		rows = append(rows, more...)
	}
	return nil, fail(ExitError, errors.New("too many pages; narrow the request"))
}
