// Package catalog turns the platform's MCP tool catalogue into CLI commands.
//
// data holds one folder per module; module.go describes the files in it. Every
// service.json is a snapshot from cloud_platform's apps/mcpserver/tools/catalog
// (see data/SOURCE for the commit; scripts/sync-catalog.sh refreshes it). All
// modules are vendored; enabledModules decides which become commands.
package catalog

import (
	"embed"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode"

	"github.com/DataDack/ddack-cli/internal/brand"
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
	Pages   *Paginator `json:"-"`
	custom  Customization
	waiter  *Waiter
	suggest map[string]Suggestion
}

// Schema is the part of a tool's JSON schema the CLI uses.
type Schema struct {
	Properties map[string]Property `json:"properties"`
	Required   []string            `json:"required"`
}

// Property is one input.
type Property struct {
	Type        string `json:"type"`
	Description string `json:"description"`
	Enum        []any  `json:"enum"`
	Items       *struct {
		Type string `json:"type"`
	} `json:"items"`
}

// Group is one catalogue file.
type Group struct {
	Name        string `json:"section"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Tools       []Tool `json:"tools"`
}

type loaded struct {
	groups []Group
	byName map[string]*Tool
	// sources are the things tab can list, by "module/resource".
	sources map[string]*SuggestionSource
	err     error
}

var load = sync.OnceValue(func() loaded {
	dirs, err := fs.ReadDir(files, "data")
	if err != nil {
		return loaded{err: err}
	}
	out := loaded{byName: map[string]*Tool{}, sources: map[string]*SuggestionSource{}}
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

// Supported reports a tool that can run from its template. The others are Go
// code in the MCP server and cannot become commands from data.
func (t *Tool) Supported() bool { return !t.Custom && t.Request != nil }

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
	"columns": true, "yes": true, "debug": true, "help": true,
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
)

// Help is the command's long description, reworded for a person at a shell.
func (t *Tool) Help() string {
	d, perm := t.Description, ""
	if m := iamNote.FindStringSubmatch(d); m != nil {
		perm = m[1]
	}
	d = iamTail.ReplaceAllString(d, "")
	if o := t.custom.Description; o != "" {
		d = o
	}
	d = strings.TrimSpace(CleanRefs(confirmWith.ReplaceAllString(d, "")))
	if n := t.PaidNote(); n != "" {
		d += "\n\n" + n + " You are asked to confirm first."
	}
	if perm != "" {
		d += "\n\nPermission: " + perm
	}
	return d
}

// CleanRefs rewrites tool names in catalogue text to runnable commands.
func CleanRefs(s string) string {
	s = toolRef.ReplaceAllString(s, "$1")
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
	d, _, _ := strings.Cut(t.Help(), "\n")
	d = strings.ReplaceAll(d, "`", "")
	if i := strings.Index(d, ". "); i > 0 {
		d = d[:i]
	}
	d = strings.TrimSuffix(d, ".")
	if r := []rune(d); len(r) > 90 {
		d = string(r[:89]) + "…"
	}
	return d
}

// InputHelp is a flag's description.
func (t *Tool) InputHelp(input string) string {
	d := t.Input.Properties[input].Description
	if o := t.custom.Inputs[input].Help; o != "" {
		d = o
	}
	d = strings.ReplaceAll(CleanRefs(d), "`", "")
	if strings.HasSuffix(d, "(path)") {
		return ""
	}
	return d
}

var placeholderSeg = regexp.MustCompile(`^\{[A-Za-z0-9_]+\}$`)

// Getter finds the read that shows the resource a write acted on. segs is how
// many "/"-separated parts of the write's URL name the resource; collection is
// true for a create, whose id is in the response.
func (t *Tool) Getter() (get *Tool, segs int, collection bool) {
	if t.Request == nil || strings.Contains(t.Request.URL, "?") {
		return nil, 0, false
	}
	parts := strings.Split(t.Request.URL, "/")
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
			if c.Method != "GET" || c.Request == nil {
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
