// Package catalog turns the platform's MCP tool catalogue into CLI commands.
//
// data holds one folder per module; module.go describes the files in it. Every
// service.json is a snapshot from cloud_platform's apps/mcpserver/tools/catalog
// (see data/SOURCE for the commit; scripts/sync-catalog.sh refreshes it). All
// modules are vendored; enabledModules decides which become commands.
package catalog

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode"

	"github.com/DataDack/cli/internal/brand"
)

//go:embed data
var files embed.FS

// Tool is one catalogue entry.
type Tool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Input       Schema `json:"input"`
	Method      string `json:"method"`
	Request     *Spec  `json:"request"`
	Account     bool   `json:"account"`
	Custom      bool   `json:"custom"`
	ReadOnly    bool   `json:"read_only"`
	Destructive bool   `json:"destructive"`
	Sensitive   bool   `json:"sensitive"`
	Group       string `json:"-"`

	// Pages says how to read a list page by page; nil for anything else.
	Pages    *Paginator `json:"-"`
	Examples []Example  `json:"-"`

	custom  Customization
	waiter  *Waiter
	suggest map[string]Suggestion
	// KeyInBody: the Idempotency-Key goes in the request as an input.
	KeyInBody bool `json:"-"`
}

// Schema is the part of a tool's JSON schema the CLI uses.
type Schema struct {
	Properties map[string]Property `json:"properties"`
	Required   []string            `json:"required"`
}

// Property is one input, or a field inside one.
type Property struct {
	Type        string              `json:"type"`
	Description string              `json:"description"`
	Enum        []any               `json:"enum"`
	Minimum     json.Number         `json:"minimum"`
	Maximum     json.Number         `json:"maximum"`
	Items       *Property           `json:"items"`
	Properties  map[string]Property `json:"properties"`
	Required    []string            `json:"required"`
}

// Group is one catalogue file.
type Group struct {
	Name        string `json:"section"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Tools       []Tool `json:"tools"`
	// Sections come from sections.json and name every supported command once.
	Sections []Section `json:"-"`
}

// Section is the heading a command is listed under, and its place in the list.
func (g *Group) Section(command string) (title string, place int) {
	for _, s := range g.Sections {
		for _, c := range s.Commands {
			if c == command {
				return s.Title, place
			}
			place++
		}
	}
	return "", place
}

type loaded struct {
	groups []Group
	byName map[string]*Tool
	// sources are the things tab can list, by "module/resource".
	sources map[string]*SuggestionSource
	// serials are the numbered ones, by prefix.
	serials map[string]*SuggestionSource
	err     error
}

var load = sync.OnceValue(func() loaded {
	dirs, err := fs.ReadDir(files, "data")
	if err != nil {
		return loaded{err: err}
	}
	out := loaded{byName: map[string]*Tool{}, sources: map[string]*SuggestionSource{}, serials: map[string]*SuggestionSource{}}
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		g, c, err := loadModule(d.Name())
		if err != nil {
			return loaded{err: err}
		}
		out.groups = append(out.groups, g)
		for name, src := range c.Resources {
			out.sources[g.Name+"/"+name] = src
		}
	}
	for i := range out.groups {
		for j := range out.groups[i].Tools {
			t := &out.groups[i].Tools[j]
			if out.byName[t.Name] != nil {
				return loaded{err: fmt.Errorf("catalogue: %s appears twice", t.Name)}
			}
			out.byName[t.Name] = t
		}
	}
	for name, src := range out.sources {
		if src.Tool = out.byName[src.List]; src.Tool == nil {
			return loaded{err: fmt.Errorf("catalogue: suggestions for %s come from %q, which does not exist", name, src.List)}
		}
		// A list that needs an input, such as one VM's security groups, cannot
		// look a number up on its own.
		if src.Serial != "" && len(src.Tool.Input.Required) == 0 {
			if out.serials[src.Serial] != nil {
				return loaded{err: fmt.Errorf("catalogue: two resources are numbered %s-N", src.Serial)}
			}
			out.serials[src.Serial] = src
		}
	}
	return out
})

// All returns every vendored group.
func All() ([]Group, error) { l := load(); return l.groups, l.err }

// Enabled returns the groups that become commands.
func Enabled() ([]Group, error) {
	l := load()
	if l.err != nil {
		return nil, l.err
	}
	var out []Group
	for _, want := range enabledModules {
		found := false
		for _, g := range l.groups {
			if g.Name == want {
				out, found = append(out, g), true
			}
		}
		if !found {
			return nil, fmt.Errorf("catalogue: enabled group %q does not exist", want)
		}
	}
	return out, nil
}

func isEnabled(group string) bool {
	for _, g := range enabledModules {
		if g == group {
			return true
		}
	}
	return false
}

// Lookup finds a tool by its catalogue name, in any group.
func Lookup(name string) *Tool { return load().byName[name] }

// Supported reports a tool that becomes a command. The others are Go code in
// the MCP server, which data cannot run, or are left out on purpose.
func (t *Tool) Supported() bool { return !t.Custom && t.Request != nil && t.custom.LeaveOut == "" }

// Unsupported lists the tools that are not Supported, in every group.
func Unsupported() []string {
	var out []string
	for name, t := range load().byName {
		if !t.Supported() {
			out = append(out, t.Group+"/"+name)
		}
	}
	sort.Strings(out)
	return out
}

// Source is the commit the snapshot came from.
func Source() string {
	raw, _ := files.ReadFile("data/SOURCE")
	for _, line := range strings.Split(string(raw), "\n") {
		if v, ok := strings.CutPrefix(line, "commit: "); ok {
			return strings.TrimSpace(v)
		}
	}
	return "unknown"
}

// Command is the tool's command name.
func (t *Tool) Command() string {
	if n := t.custom.Command; n != "" {
		return n
	}
	return t.Name
}

// GlobalFlags are the flags the CLI itself owns. An input with one of these
// names gets a "param-" prefix so it can never be mistaken for the global one.
var GlobalFlags = map[string]bool{
	"profile": true, "endpoint": true, "account-id": true, "output": true, "query": true,
	"columns": true, "color": true, "no-pager": true, "yes": true, "debug": true, "help": true,
	"all": true, "wait": true, "wait-timeout": true, "input": true, "idempotency-key": true,
}

// Flag is the flag name of an input.
func (t *Tool) Flag(input string) string {
	if n := t.custom.Inputs[input].Flag; n != "" {
		return n
	}
	name := kebab(input)
	if GlobalFlags[name] {
		return "param-" + name
	}
	return name
}

func kebab(s string) string {
	var b strings.Builder
	for i, r := range s {
		switch {
		case r == '_' || r == '.' || r == ' ':
			b.WriteByte('-')
		case unicode.IsUpper(r):
			if i > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(unicode.ToLower(r))
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// IsSecret reports an input that must not be passed as a flag value.
func IsSecret(input string) bool { return secretInputs[input] }

// PaidNote is the sentence shown before a command that costs money, or "".
func (t *Tool) PaidNote() string {
	if t.ReadOnly {
		return ""
	}
	if n := t.custom.Paid; n != "" {
		return n
	}
	// A tool nobody has reviewed yet: believe its description.
	if t.custom.NotPaid == "" && strings.Contains(t.Description, "costs money") {
		return "This charges your wallet."
	}
	return ""
}

// NeedsTypedConfirm reports a command that destroys something.
func (t *Tool) NeedsTypedConfirm() bool {
	return !t.ReadOnly && (t.Destructive || t.custom.Destructive || t.Method == "DELETE")
}

// idempotentRoutes are the server routes that honour Idempotency-Key, read from
// data/idempotent_routes.txt (scripts/sync-idempotent-routes.py). A write
// anywhere else is never retried automatically: the server would run it twice.
var idempotentRoutes = sync.OnceValue(func() (routes struct{ yes, no [][]string }) {
	raw, err := files.ReadFile("data/idempotent_routes.txt")
	if err != nil {
		panic(err) // embedded at build time
	}
	for line := range strings.Lines(string(raw)) {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		if not, ok := strings.CutPrefix(line, "!"); ok {
			routes.no = append(routes.no, routeParts(not))
		} else {
			routes.yes = append(routes.yes, routeParts(line))
		}
	}
	return routes
})

// routeParts splits "POST /a/b" into its method and path segments.
func routeParts(route string) []string {
	return strings.Split(strings.TrimRight(strings.Replace(route, " ", "", 1), "/"), "/")
}

// HonoursIdempotency reports whether the server deduplicates this request by
// its Idempotency-Key, which is what makes an automatic retry safe.
func HonoursIdempotency(method, reqPath string) bool {
	p, _, _ := strings.Cut(reqPath, "?")
	got := routeParts(method + " " + p)
	in := func(routes [][]string) bool {
		return slices.ContainsFunc(routes, func(want []string) bool {
			return slices.EqualFunc(want, got, func(w, g string) bool {
				return w == g || (g != "" && strings.HasPrefix(w, ":"))
			})
		})
	}
	r := idempotentRoutes()
	return in(r.yes) && !in(r.no)
}

var (
	toolRef     = regexp.MustCompile(`\bdatadack-([a-z][a-z0-9-]*[a-z0-9])\b`)
	bareRef     = regexp.MustCompile(`\b[a-z]+(?:-[a-z0-9]+)+\b`)
	confirmWith = regexp.MustCompile(`\s*(?:This costs money from the account's wallet: confirm|Confirm) with the person first\.`)
	iamNote     = regexp.MustCompile(`\s*IAM: ([a-z0-9_:+*.-]*[a-z0-9_*])`)
	iamTail     = regexp.MustCompile(`\s*IAM: .*$`)
	permission  = regexp.MustCompile(`^[a-z]+:[a-z]+:[a-z*]+$`)
	ourAn       = regexp.MustCompile(`\b([Aa]) DataDack ([aeiou])`) // "a DataDack account" is "an account" without the name
	ourName     = regexp.MustCompile(`\bDataDack (VM|security group|account)`)
	snakeName   = regexp.MustCompile(`\b[a-z][a-z0-9]*(?:_[a-z0-9]+)+\b`)
)

// Help is the command's long description, reworded for a person at a shell.
func (t *Tool) Help() string {
	d := iamTail.ReplaceAllString(t.Description, "")
	if o := t.custom.Description; o != "" {
		d = o
	}
	d = strings.TrimSpace(t.optionNames(CleanRefs(confirmWith.ReplaceAllString(d, "")), t.mentions(d)))
	if n := t.PaidNote(); n != "" {
		d += "\n\n" + n
	}
	return d
}

// Permission is the IAM permission the command needs, or "" when the catalogue
// does not name exactly one.
func (t *Tool) Permission() string {
	if m := iamNote.FindStringSubmatch(t.Description); m != nil && permission.MatchString(m[1]) {
		return m[1]
	}
	return ""
}

// mentions lists the commands a text names.
func (t *Tool) mentions(text string) []*Tool {
	var out []*Tool
	for _, m := range bareRef.FindAllString(toolRef.ReplaceAllString(text, "$1"), -1) {
		if o := Lookup(m); o != nil && o != t && isEnabled(o.Group) && !slices.Contains(out, o) {
			out = append(out, o)
		}
	}
	return out
}

// SeeAlso lists the commands the description names.
func (t *Tool) SeeAlso() []*Tool {
	d := t.custom.Description
	if d == "" {
		d = t.Description
	}
	return t.mentions(d)
}

// optionNames turns the API's input names into the options people type, for
// this command and for the ones the text names.
func (t *Tool) optionNames(s string, others []*Tool) string {
	return snakeName.ReplaceAllStringFunc(s, func(m string) string {
		for _, o := range append([]*Tool{t}, others...) {
			if _, ok := o.Input.Properties[m]; ok {
				if IsSecret(m) {
					return "--" + o.Flag(m) + "-stdin"
				}
				return "--" + o.Flag(m)
			}
		}
		return m
	})
}

// CleanRefs rewrites tool names in catalogue text to runnable commands.
func CleanRefs(s string) string {
	s = ourAn.ReplaceAllString(toolRef.ReplaceAllString(s, "$1"), "${1}n $2")
	s = ourName.ReplaceAllString(s, "$1")
	return bareRef.ReplaceAllStringFunc(s, func(m string) string {
		t := Lookup(m)
		if t == nil || !isEnabled(t.Group) {
			return m
		}
		return "`" + brand.Binary + " " + t.Group + " " + t.Command() + "`"
	})
}

// Short is the one-line description.
func (t *Tool) Short() string {
	if t.custom.Summary != "" {
		return t.custom.Summary
	}
	d, _, _ := strings.Cut(strings.ReplaceAll(t.Help(), "`", ""), "\n")
	d, _, _ = strings.Cut(d, ". ")
	return strings.TrimSuffix(d, ".")
}

// sharedInputs explains inputs that mean the same in every command.
var sharedInputs = sync.OnceValue(func() map[string]string {
	out := map[string]string{}
	if _, err := readJSON("data/inputs.json", true, &out); err != nil {
		panic(err) // embedded at build time
	}
	return out
})

// InputHelp explains an input. Commands in it are in backquotes.
func (t *Tool) InputHelp(input string) string {
	d := t.custom.Inputs[input].Help
	if d == "" {
		d = t.Input.Properties[input].Description
	}
	if d == "" || strings.HasSuffix(d, "(path)") {
		d = sharedInputs()[input]
		if src, _ := t.Suggest(input); src != nil && isEnabled(src.Tool.Group) && src.Tool != t {
			d = strings.TrimSuffix(d, ".") + ", from " + src.Tool.Name + "."
		}
	}
	return t.optionNames(CleanRefs(d), t.mentions(d))
}

var placeholderSeg = regexp.MustCompile(`^\{[A-Za-z0-9_]+\}$`)

// Getter finds the read that shows the resource a write acted on. segs is how
// many "/"-separated parts of the write's URL name the resource; collection is
// true for a create, whose id is in the response.
func (t *Tool) Getter() (get *Tool, segs int, collection bool) {
	if t.Request == nil || strings.Contains(t.Request.URL, "?") {
		return nil, 0, false
	}
	parts := strings.Split(strings.TrimSuffix(t.Request.URL, "/"), "/")
	if t.Method == "POST" && !strings.Contains(t.Request.URL, "{") {
		if g := getAt(append(append([]string{}, parts...), "{id}")); g != nil {
			return g, len(parts) + 1, true
		}
		return nil, 0, false
	}
	// The outermost resource wins: detaching a security group from a VM is
	// about the VM.
	for i, p := range parts {
		if placeholderSeg.MatchString(p) {
			if g := getAt(parts[:i+1]); g != nil {
				return g, i + 1, false
			}
		}
	}
	return nil, 0, false
}

func getAt(parts []string) *Tool {
	l := load()
	for gi := range l.groups {
		for i := range l.groups[gi].Tools {
			c := &l.groups[gi].Tools[i]
			if c.Method != "GET" || !c.Supported() {
				continue
			}
			cp := strings.Split(c.Request.URL, "/")
			if len(cp) != len(parts) {
				continue
			}
			same := true
			for k := range cp {
				if cp[k] != parts[k] && !(placeholderSeg.MatchString(cp[k]) && placeholderSeg.MatchString(parts[k])) {
					same = false
					break
				}
			}
			if same {
				return c
			}
		}
	}
	return nil
}
