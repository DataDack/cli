package catalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strings"
)

// Each module is a folder in data, laid out as the AWS CLI lays out a service:
//
//	service.json         every operation: inputs, route, read-only or not.
//	                     Synced from cloud_platform; never edited here.
//	customizations.json  what the CLI words or treats differently, per operation
//	paginators.json      where each list keeps its rows, and how --all reads on
//	waiters.json         which status --wait waits for, where it is not obvious
//	completions.json     what tab suggests for each input
//	examples.json        the examples on a command's help page
//	sections.json        the headings commands are listed under, and their order
//
// data/inputs.json explains inputs that mean the same everywhere, such as region.
//
// Only service.json is required. A module becomes commands when it is in
// enabledModules; the tests then insist that the other files are complete.
var enabledModules = []string{
	"compute", "autoscaling", "load-balancing", "networking", "vpn", "firewall", "storage", "gameservers", "dedicated", "hosting", "serverless", "api-gateway", "managed-apps", "automations", "domains", "monitoring", "iam", "sso", "billing", "account", "support", "integrations", "catalog",
}

// Customization is what the CLI does differently from service.json.
type Customization struct {
	Command     string `json:"command"`     // command name, when not the operation's
	Summary     string `json:"summary"`     // the one line shown in lists of commands
	Description string `json:"description"` // replaces wording written for an AI model
	// Paid is the sentence shown before a command that charges the wallet.
	// NotPaid says why one that mentions money charges nothing. Every write
	// that mentions money needs one of the two.
	Paid    string `json:"paid"`
	NotPaid string `json:"not_paid"`
	// Destructive marks a command that cannot be undone though service.json
	// does not say so.
	Destructive bool                          `json:"destructive"`
	Inputs      map[string]InputCustomization `json:"inputs"`
	Money       map[string]Unit               `json:"money"` // response field -> unit
	// LeaveOut says why an operation is no command, because it does not do
	// what it says yet.
	LeaveOut string `json:"leave_out"`
}

// InputCustomization renames an input's flag or replaces its help.
type InputCustomization struct {
	Flag string `json:"flag"`
	Help string `json:"help"`
	// Fields replaces the help of fields inside a JSON input, by their path:
	// "port", or "peer.cidr" for a field of a field.
	Fields map[string]string `json:"fields"`
}

// describe gives a field inside p other words, and reports whether it exists.
func describe(p *Property, path, help string) bool {
	if p.Items != nil {
		return describe(p.Items, path, help)
	}
	name, rest, deeper := strings.Cut(path, ".")
	f, ok := p.Properties[name]
	if ok && deeper {
		ok = describe(&f, rest, help)
	} else {
		f.Description = help
	}
	if ok {
		p.Properties[name] = f
	}
	return ok
}

// bodyKey is the input of the few operations that want their Idempotency-Key
// in the request itself.
const bodyKey = "idempotency_key"

// Section is a heading in a list of commands.
type Section struct {
	Title    string   `json:"title"`
	Commands []string `json:"commands"`
}

// Example is one way to run a command.
type Example struct {
	Title string `json:"title"`
	Args  string `json:"args"` // the options, as typed in a shell
}

// Paginator says how a list is read page by page.
type Paginator struct {
	Style string `json:"style"` // "page", "cursor" or "offset" (rows to skip)
	Input string `json:"input"` // the query parameter that selects the page
	// Next is for a cursor in the answer itself: query parameter -> the field
	// that holds its value for the next page. There may be two, which go
	// together.
	Next map[string]string `json:"next"`
	// Inside is the field of a row that holds the row itself: {"id", "row"}.
	// Tables and tab show what is inside.
	Inside string `json:"inside"`
	// Rows is the field holding the rows, when the API wraps them in an object.
	// Tables then show the rows; JSON output is left as the API sent it.
	Rows string `json:"rows"`
}

// Waiter names the status a command settles in, chosen by one of its inputs.
type Waiter struct {
	Status struct {
		Input string            `json:"input"`
		Is    map[string]string `json:"is"`
	} `json:"status"`
}

// Suggestion says where an input's values come from.
type Suggestion struct {
	// Resource is a name in this module's resources, or "module/name".
	Resource string `json:"resource"`
	// With passes inputs already typed to the list: list input -> this input.
	With map[string]string `json:"with"`
	// Match keeps rows whose field equals an input already typed.
	Match map[string]string `json:"match"`
}

// Source lists the values of one kind of resource.
type SuggestionSource struct {
	List  string   `json:"list"`  // the read that lists them
	ID    string   `json:"id"`    // the field to suggest
	Label []string `json:"label"` // fields shown beside it
	// Rows is a list inside each row to use instead. Its rows can reach the
	// outer one as "parent.<field>".
	Rows string `json:"rows"`
	// Serial is what the console puts before the resource's number: VM for
	// VM-17. Only for resources numbered by one count for all accounts, which
	// compute_manager has and cloud_platform has not.
	Serial string `json:"serial"`

	Tool *Tool `json:"-"`
}

type completions struct {
	Resources map[string]*SuggestionSource     `json:"resources"`
	Commands  map[string]map[string]Suggestion `json:"commands"`
}

// readJSON reads a module file into v. Unknown fields are refused, because a
// misspelt "paid" would silently stop a command asking before it charges.
func readJSON(file string, strict bool, v any) (bool, error) {
	raw, err := files.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	if strict {
		dec.DisallowUnknownFields()
	}
	if err := dec.Decode(v); err != nil {
		return false, fmt.Errorf("catalogue %s: %w", file, err)
	}
	return true, nil
}

// loadModule reads one folder.
func loadModule(name string) (Group, completions, error) {
	dir := "data/" + name + "/"
	var g Group
	var c completions
	if ok, err := readJSON(dir+"service.json", false, &g); err != nil || !ok {
		return g, c, errors.Join(err, missing(ok, dir+"service.json"))
	}
	if g.Name != name {
		return g, c, fmt.Errorf("catalogue %sservice.json declares section %q", dir, g.Name)
	}
	custom, pages, waits, examples := map[string]Customization{}, map[string]*Paginator{}, map[string]*Waiter{}, map[string][]Example{}
	for file, v := range map[string]any{"customizations": &custom, "paginators": &pages, "waiters": &waits, "completions": &c, "examples": &examples, "sections": &g.Sections} {
		if _, err := readJSON(dir+file+".json", true, v); err != nil {
			return g, c, err
		}
	}
	known := map[string]bool{}
	for i := range g.Tools {
		t := &g.Tools[i]
		known[t.Name] = true
		t.Group, t.custom, t.Pages, t.waiter, t.suggest = name, custom[t.Name], pages[t.Name], waits[t.Name], c.Commands[t.Name]
		t.Examples = examples[t.Name]
		if _, has := t.Input.Properties[bodyKey]; has {
			// The CLI makes one itself, or takes --idempotency-key.
			t.KeyInBody = true
			delete(t.Input.Properties, bodyKey)
			t.Input.Required = slices.DeleteFunc(t.Input.Required, func(r string) bool { return r == bodyKey })
		}
		for in, c := range t.custom.Inputs {
			p := t.Input.Properties[in]
			for path, help := range c.Fields {
				if !describe(&p, path, help) {
					return g, completions{}, fmt.Errorf("catalogue %scustomizations.json: %s has no field %s.%s", dir, t.Name, in, path)
				}
			}
		}
	}
	check := func(file, op string) error {
		if known[op] {
			return nil
		}
		return fmt.Errorf("catalogue %s%s.json names %q, which is not in service.json", dir, file, op)
	}
	var errs []error
	for n := range custom {
		errs = append(errs, check("customizations", n))
	}
	for n := range pages {
		errs = append(errs, check("paginators", n))
	}
	for n := range waits {
		errs = append(errs, check("waiters", n))
	}
	for n := range examples {
		errs = append(errs, check("examples", n))
	}
	for n := range c.Commands {
		errs = append(errs, check("completions", n))
	}
	return g, c, errors.Join(errs...)
}

func missing(ok bool, file string) error {
	if ok {
		return nil
	}
	return fmt.Errorf("catalogue: %s is missing", file)
}

// Suggest returns where an input's values come from, or nil.
func (t *Tool) Suggest(input string) (*SuggestionSource, Suggestion) {
	s, ok := t.suggest[input]
	if !ok {
		return nil, s
	}
	module, name, qualified := strings.Cut(s.Resource, "/")
	if !qualified {
		module, name = t.Group, s.Resource
	}
	return load().sources[module+"/"+name], s
}

// AccountSource lists the accounts of the signed-in person.
func AccountSource() *SuggestionSource { return load().sources["account/account"] }

// WaitTarget is the status --wait looks for, or "" for "any settled status".
func (t *Tool) WaitTarget(args map[string]any) string {
	if t.waiter == nil {
		return ""
	}
	v, _ := args[t.waiter.Status.Input].(string)
	return t.waiter.Status.Is[v]
}

// moneyWords finds a description that talks about charging.
var moneyWords = regexp.MustCompile(`(?i)costs money|wallet|\bcharge[sd]?\b|\bbilled\b|\bbilling (moves|ends|starts)\b|₹`)

// secretInputs are never accepted as a flag value, in any module: a flag lands
// in the shell history and in the process list. They are read from stdin or a
// hidden prompt.
var secretInputs = map[string]bool{
	"admin_password": true, "password": true, "shared_secret": true, "private_key": true,
	"secret_access_key": true, "otp": true,
}
