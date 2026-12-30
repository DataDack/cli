package cli

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/DataDack/cli/internal/auth"
	"github.com/DataDack/cli/internal/brand"
	"github.com/DataDack/cli/internal/catalog"
	"github.com/DataDack/cli/internal/help"
)

// Help. Every command has one page, shown by "help" after it, by --help and by
// man. A module or the bare command typed on its own shows the short page.

// wantsHelp turns "ddc compute help" and "ddc help compute" into
// "ddc compute --help". Only the words before the first option count, so a
// value that happens to be "help" is left alone.
func wantsHelp(args []string) []string {
	n := slices.IndexFunc(args, func(s string) bool { return strings.HasPrefix(s, "-") })
	if n < 0 {
		n = len(args)
	}
	words, options := args[:n], args[n:]
	switch {
	case n == 0:
		return args
	case words[0] == "help":
		words = words[1:]
	case words[n-1] == "help":
		words = words[:n-1]
	default:
		return args
	}
	return slices.Concat(words, []string{"--help"}, options)
}

// showHelp prints a command's page, in a pager when a person is looking.
func (a *App) showHelp(c *cobra.Command) {
	a.page(a.helpPage(c).Text(cmp.Or(a.Width, 80), a.outStyle()))
}

// helpPage is the full page of any command.
func (a *App) helpPage(c *cobra.Command) help.Page {
	switch {
	case !c.HasParent():
		return a.rootPage(c)
	case a.tools[c] != nil:
		return a.toolPage(c, a.tools[c])
	case a.groups[c] != nil:
		return a.groupPage(c, a.groups[c])
	}
	return a.plainPage(c)
}

func commands(c *cobra.Command, group string) help.List {
	var out help.List
	for _, s := range c.Commands() {
		if !s.Hidden && (group == "" || s.GroupID == group) {
			out = append(out, help.Entry{Name: s.Name(), Text: s.Short})
		}
	}
	return out
}

// capitals makes a heading, and leaves the s of "VPCs" small.
func capitals(title string) string {
	words := strings.Fields(title)
	for i, w := range words {
		if stem, ok := strings.CutSuffix(w, "s"); !ok || len(stem) < 2 || stem != strings.ToUpper(stem) {
			words[i] = strings.ToUpper(w)
		}
	}
	return strings.Join(words, " ")
}

// sections lists a module's commands under their headings.
func sections(c *cobra.Command, g *catalog.Group) []help.Section {
	names := commands(c, "").Names()
	var out []help.Section
	for _, s := range g.Sections {
		var l help.List
		for _, name := range s.Commands {
			if sub, _, err := c.Find([]string{name}); err == nil && sub != c {
				l = append(l, help.Entry{Name: name, Text: sub.Short})
			}
		}
		out = append(out, help.Section{Title: capitals(s.Title), Blocks: []help.Block{help.Aligned{List: l, Names: names}}})
	}
	return out
}

func hints(lines ...help.Entry) help.Section {
	return help.Section{Title: "HELP", Blocks: []help.Block{help.List(lines)}}
}

// shortPage is what a command that only holds others shows on its own.
func (a *App) shortPage(c *cobra.Command) help.Page {
	path := c.CommandPath()
	p := help.Page{Name: path, Summary: c.Short}
	if c.HasParent() {
		p.Sections = []help.Section{{Title: "USAGE", Blocks: []help.Block{help.Code(path + " <command> [options]")}}}
		if g := a.groups[c]; g != nil {
			p.Sections = append(p.Sections, sections(c, g)...)
		} else {
			p.Sections = append(p.Sections, help.Section{Title: "COMMANDS", Blocks: []help.Block{commands(c, "")}})
		}
		p.Sections = append(p.Sections, hints(help.Entry{Name: path + " <command> help", Text: "A command's options and examples"}))
		return p
	}
	p.Sections = []help.Section{
		{Title: "USAGE", Blocks: []help.Block{help.Code(path + " <service> <command> [options]")}},
		{Title: "SERVICES", Blocks: []help.Block{commands(c, "services")}},
		{Title: "SETUP", Blocks: []help.Block{commands(c, "setup")}},
		hints(
			help.Entry{Name: path + " help", Text: "The manual"},
			help.Entry{Name: path + " <service>", Text: "A service's commands"},
			help.Entry{Name: path + " <service> <command> help", Text: "A command's options and examples"},
		),
	}
	return p
}

func head(name, summary string) help.Section {
	return help.Section{Title: "NAME", Blocks: []help.Block{help.Para("`" + name + "` - " + summary)}}
}

func (a *App) rootPage(c *cobra.Command) help.Page {
	b := brand.Binary
	return help.Page{Name: b, Summary: c.Short, Sections: []help.Section{
		head(b, c.Short),
		{Title: "SYNOPSIS", Blocks: []help.Block{help.Code(b + " <service> <command> [options]")}},
		{Title: "DESCRIPTION", Blocks: []help.Block{
			help.Para(named("Manage your DataDack Cloud account from a terminal or a script. Sign in once with `{cmd} login`, then run a command from one of the services below.")),
			help.Para(named("Type `help` after a service or a command to read about it, as in `{cmd} compute create-vm help`. Press Tab to complete commands, options and values.")),
		}},
		{Title: "SERVICES", Blocks: []help.Block{commands(c, "services")}},
		{Title: "SETUP", Blocks: []help.Block{commands(c, "setup")}},
		globalOptions(c),
		{Title: "INPUT", Blocks: []help.Block{
			help.Para("A boolean option is true when given; write --option=false for false. Options marked (JSON) take JSON text or file://PATH."),
			help.Para("--input takes a JSON file with all the options of a command, by their API names, or - to read it from stdin. Options on the command line win over it. A password or key is never an option's value: it is read from a hidden prompt or from stdin."),
		}},
		{Title: "IDS", Blocks: []help.Block{
			help.Para("Tables show the ids the console shows, such as VM-17 or VPC-3. Every option that takes an id accepts that, in capitals or not, or the UUID. json, yaml and text output hold the UUID as `id` and the number as `tenant_serial`; in a table --columns id,uuid shows both."),
			help.Para("A resource without a number, such as a resource group, is known by its UUID only. So is one that was deleted."),
		}},
		{Title: "OUTPUT", Blocks: []help.Block{
			help.List{
				{Name: "table", Text: "For people. Amounts are in ₹. This is the default."},
				{Name: "json", Text: "What the API returned. Wallet top-up and payment amounts are in paise."},
				{Name: "yaml", Text: "The same as json, as YAML."},
				{Name: "text", Text: "Values separated by tabs, without a heading, for scripts."},
			},
			help.Para("Only the result goes to stdout. Messages, prompts and errors go to stderr. --query picks part of the result: a field (`id`), a row (`[0].name`) or a field of every row (`[].id`)."),
		}},
		{Title: "CONFIRMATION", Blocks: []help.Block{
			help.Para("A command that cannot be undone asks you to type the resource's id. A command that charges your wallet asks first. --yes answers both. Without a terminal and without --yes such a command does not run."),
		}},
		{Title: "ENVIRONMENT", Blocks: []help.Block{help.List{
			{Name: "DATADACK_ACCESS_KEY", Text: "An sk_ access key to use instead of signing in"},
			{Name: "DATADACK_ACCOUNT_ID", Text: "The account to act in"},
			{Name: "DATADACK_PROFILE", Text: "The saved profile to use"},
			{Name: "DATADACK_ENDPOINT", Text: "API address, " + auth.DefaultEndpoint + " by default"},
			{Name: "DATADACK_CONFIG_DIR", Text: "Settings folder, ~/.ddc by default"},
			{Name: "DATADACK_AUTO_UPDATE", Text: "What to do about new versions: on, notify or off"},
			{Name: "DATADACK_PAGER", Text: "Program that shows help, PAGER or less by default; empty for none"},
			{Name: "NO_COLOR", Text: "Set to anything to turn colours off"},
		}}},
		{Title: "EXIT STATUS", Blocks: []help.Block{exitCodes}},
		{Title: "EXAMPLES", Blocks: []help.Block{
			help.Para("Sign in with your browser:"), help.Code(named("{cmd} login")),
			help.Para("List your VMs:"), help.Code(named("{cmd} compute list-vms")),
			help.Para("Print the id of every VM, one per line:"), help.Code(named("{cmd} compute list-vms --all --query '[].id' --output text")),
			help.Para("Stop a VM and wait until it has stopped:"), help.Code(named("{cmd} compute vm-power --instance-id VM_ID --action stop --wait")),
		}},
	}}
}

var exitCodes = help.List{
	{Name: "0", Text: "Done"},
	{Name: "1", Text: "The API refused the request, or another error"},
	{Name: "2", Text: "Wrong command, option or input; nothing was sent"},
	{Name: "3", Text: "Not signed in, or the key was refused"},
	{Name: "4", Text: "Not allowed"},
	{Name: "5", Text: "Not found"},
	{Name: "6", Text: "Conflict with the resource's present state"},
	{Name: "7", Text: "API unreachable, rate limited or failing"},
	{Name: "8", Text: "--wait ended in a failure or ran out of time"},
	{Name: "9", Text: "Not confirmed; nothing was changed"},
	{Name: "130", Text: "Interrupted"},
}

func (a *App) groupPage(c *cobra.Command, g *catalog.Group) help.Page {
	path := c.CommandPath()
	about := []help.Section{
		head(path, g.Title),
		{Title: "SYNOPSIS", Blocks: []help.Block{help.Code(path + " <command> [options]")}},
		{Title: "DESCRIPTION", Blocks: []help.Block{
			help.Para(catalog.CleanRefs(g.Description)),
			help.Para("Type `" + path + " <command> help` for a command's options and examples."),
		}},
	}
	return help.Page{Name: path, Summary: g.Title, Sections: slices.Concat(about, sections(c, g), []help.Section{globalOptions(c)})}
}

func plainOptions(c *cobra.Command) []typedOption {
	var out []typedOption
	c.LocalNonPersistentFlags().VisitAll(func(f *pflag.Flag) {
		if f.Hidden || f.Name == "help" {
			return
		}
		o := typedOption{name: "--" + f.Name, usage: "[--" + f.Name + " <value>]", kind: "string", text: sentence(f.Usage)}
		if f.Value.Type() == "bool" {
			o.usage, o.kind = "[--"+f.Name+"]", "boolean"
		}
		out = append(out, o)
	})
	return out
}

func plainSynopsis(c *cobra.Command) string {
	s := c.CommandPath()
	for _, o := range plainOptions(c) {
		s += "\n    " + o.usage
	}
	if c.HasAvailableSubCommands() {
		s += " <command>"
	}
	return s
}

// plainPage is for the commands written by hand: login, configure, completion.
func (a *App) plainPage(c *cobra.Command) help.Page {
	path := c.CommandPath()
	p := help.Page{Name: path, Summary: c.Short, Sections: []help.Section{head(path, c.Short)}}
	var items []help.Block
	for _, o := range plainOptions(c) {
		items = append(items, help.Item{Term: o.name, Note: "(" + o.kind + ")", Body: []help.Block{help.Para(o.text)}})
	}
	p.Sections = append(p.Sections,
		help.Section{Title: "SYNOPSIS", Blocks: []help.Block{help.Code(plainSynopsis(c))}},
		help.Section{Title: "DESCRIPTION", Blocks: prose(first(c.Long, c.Short))})
	if l := commands(c, ""); len(l) > 0 {
		p.Sections = append(p.Sections, help.Section{Title: "COMMANDS", Blocks: []help.Block{l}})
	}
	if len(items) > 0 {
		p.Sections = append(p.Sections, help.Section{Title: "OPTIONS", Blocks: items})
	}
	p.Sections = append(p.Sections, globalOptions(c))
	if c.Example != "" {
		p.Sections = append(p.Sections, help.Section{Title: "EXAMPLES", Blocks: prose(c.Example)})
	}
	return p
}

// prose reads plain text: an indented line is code, a blank one ends a
// paragraph.
func prose(s string) []help.Block {
	var out []help.Block
	var para, code []string
	flush := func() {
		if len(para) > 0 {
			out = append(out, help.Para(strings.Join(para, " ")))
		}
		if len(code) > 0 {
			out = append(out, help.Code(strings.Join(code, "\n")))
		}
		para, code = nil, nil
	}
	for _, l := range strings.Split(strings.TrimRight(s, "\n"), "\n") {
		switch t := strings.TrimSpace(l); {
		case t == "":
			flush()
		case l[0] == ' ' || l[0] == '\t':
			if len(para) > 0 {
				flush()
			}
			code = append(code, t)
		default:
			if len(code) > 0 {
				flush()
			}
			para = append(para, t)
		}
	}
	flush()
	return out
}

// sentence starts with a capital and ends with a stop.
func sentence(s string) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) == 0 {
		return ""
	}
	r[0] = unicode.ToUpper(r[0])
	return stop(string(r))
}

// stop ends a text with a full stop. Its first letter is left alone, because
// it may start with a value such as "hourly".
func stop(s string) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > 0 && !strings.ContainsRune(".?!", r[len(r)-1]) {
		r = append(r, '.')
	}
	return string(r)
}

func globalOptions(c *cobra.Command) help.Section {
	var l help.List
	c.Root().PersistentFlags().VisitAll(func(f *pflag.Flag) {
		name := "--" + f.Name
		if f.Shorthand != "" {
			name += ", -" + f.Shorthand
		}
		l = append(l, help.Entry{Name: name, Text: sentence(f.Usage)})
	})
	return help.Section{Title: "GLOBAL OPTIONS", Blocks: []help.Block{l}}
}

// typedOption is an option as a command's page explains it.
type typedOption struct {
	in    string // the catalogue's name for it; "" in a command written by hand
	name  string // --machine-type-id
	usage string // in the synopsis: [--zone <value>]
	kind  string
	must  bool
	text  string // of a command written by hand; explainInput has the others
}

// toolOptions are a catalogue command's inputs, the required ones first.
func toolOptions(t *catalog.Tool) []typedOption {
	var out []typedOption
	for _, in := range inputs(t) {
		p := t.Input.Properties[in]
		o := typedOption{in: in, name: option(t, in), kind: kind(p), must: required(t, in)}
		o.usage = o.name + " <value>"
		switch {
		case catalog.IsSecret(in):
			o.usage, o.kind = o.name, "prompt or stdin"
		case p.Type == "boolean":
			o.usage = o.name
		case p.Type == "array" && !structured(p):
			o.usage += " ..."
		}
		if !o.must {
			o.usage = "[" + o.usage + "]"
		}
		out = append(out, o)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].must && !out[j].must })
	return out
}

// ownOptions are those the CLI adds to a catalogue command, such as --wait, and
// how they look in its synopsis.
func ownOptions(c *cobra.Command) (own help.List, usage []string) {
	c.LocalNonPersistentFlags().VisitAll(func(f *pflag.Flag) {
		if !slices.Contains([]string{"all", "input", "wait", "wait-timeout", "idempotency-key"}, f.Name) {
			return
		}
		u := "--" + f.Name
		if f.Value.Type() != "bool" {
			u += " <value>"
		}
		usage = append(usage, "["+u+"]")
		own = append(own, help.Entry{Name: "--" + f.Name, Text: sentence(f.Usage)})
	})
	return own, usage
}

func toolSynopsis(c *cobra.Command, t *catalog.Tool) string {
	lines := []string{c.CommandPath()}
	for _, o := range toolOptions(t) {
		lines = append(lines, o.usage)
	}
	_, own := ownOptions(c)
	return strings.Join(append(append(lines, own...), "[global options]"), "\n    ")
}

// describe is a catalogue command's description, with what it asks before it
// runs.
func describe(t *catalog.Tool) []help.Block {
	about := paragraphs(t.Help())
	if len(about) > 1 && about[0] == help.Para(t.Short()+".") {
		about = about[1:] // NAME has just said it
	}
	switch {
	case t.NeedsTypedConfirm():
		about = append(about, help.Para("You are asked to type the resource's id to confirm. --yes skips the question."))
	case t.PaidNote() != "":
		last := len(about) - 1 // the note about the charge
		about[last] = about[last].(help.Para) + " You are asked to confirm first; --yes skips the question."
	}
	return about
}

// toolPage is a catalogue command's page.
func (a *App) toolPage(c *cobra.Command, t *catalog.Tool) help.Page {
	path := c.CommandPath()
	var items []help.Block
	for _, o := range toolOptions(t) {
		note := "(" + o.kind + ")"
		if o.must {
			note += " [required]"
		}
		items = append(items, help.Item{Term: o.name, Note: note, Body: explainInput(t, o.in, t.Input.Properties[o.in], o.must)})
	}
	own, _ := ownOptions(c)
	page := help.Page{Name: path, Summary: t.Short(), Sections: []help.Section{
		head(path, t.Short()),
		{Title: "SYNOPSIS", Blocks: []help.Block{help.Code(toolSynopsis(c, t))}},
		{Title: "DESCRIPTION", Blocks: describe(t)},
	}}
	if len(items) > 0 {
		page.Sections = append(page.Sections, help.Section{Title: "OPTIONS", Blocks: items})
	}
	page.Sections = append(page.Sections,
		help.Section{Title: "COMMAND OPTIONS", Blocks: []help.Block{own}},
		globalOptions(c),
		help.Section{Title: "EXAMPLES", Blocks: examples(t, path)})
	if perm := t.Permission(); perm != "" {
		page.Sections = append(page.Sections, help.Section{Title: "PERMISSION", Blocks: []help.Block{help.Para("`" + perm + "`")}})
	}
	if also := t.SeeAlso(); len(also) > 0 {
		var l help.List
		for _, o := range also {
			l = append(l, help.Entry{Name: brand.Binary + " " + o.Group + " " + o.Command(), Text: o.Short()})
		}
		page.Sections = append(page.Sections, help.Section{Title: "SEE ALSO", Blocks: []help.Block{l}})
	}
	return page
}

func required(t *catalog.Tool, in string) bool { return slices.Contains(t.Input.Required, in) }

// option is an input as typed.
func option(t *catalog.Tool, in string) string {
	if catalog.IsSecret(in) {
		return "--" + t.Flag(in) + "-stdin"
	}
	return "--" + t.Flag(in)
}

// structured reports a list whose rows are objects.
func structured(p catalog.Property) bool { return p.Items != nil && p.Items.Type == "object" }

func kind(p catalog.Property) string {
	switch {
	case p.Type == "array" && structured(p):
		return "JSON list"
	case p.Type == "array":
		return "list"
	case p.Type == "object", p.Type == "":
		return "JSON"
	}
	return p.Type
}

// inputText says what an input is, without its possible values and fields.
func inputText(t *catalog.Tool, in string, p catalog.Property, must bool) []help.Block {
	text := stop(t.InputHelp(in))
	switch {
	case catalog.IsSecret(in):
		text += " It is read from a hidden prompt, or from stdin when there is no terminal."
	case p.Type == "boolean" && must:
		text += " Write " + option(t, in) + "=false for false."
	case p.Type == "array" && !structured(p):
		text += " Repeat the option for more than one."
	}
	body := []help.Block{help.Para(strings.TrimSpace(text))}
	switch lo, hi := p.Minimum.String(), p.Maximum.String(); {
	case lo != "" && hi != "":
		body = append(body, help.Para("Between "+lo+" and "+hi+"."))
	case lo != "" && lo != "0":
		body = append(body, help.Para("At least "+lo+"."))
	}
	return body
}

func explainInput(t *catalog.Tool, in string, p catalog.Property, must bool) []help.Block {
	body := inputText(t, in, p, must)
	if len(p.Enum) > 0 {
		body = append(body, help.Para("Possible values:"), help.Bullets(enum(p)))
	}
	fields := row(p)
	if len(fields.Properties) > 0 {
		body = append(body, help.Para("Fields:"))
		body = append(body, fieldItems(fields)...)
		body = append(body, help.Para("JSON syntax:"), help.Code(syntax(p, "")))
	}
	return body
}

// row is what holds the fields: one row of a list, or the input itself.
func row(p catalog.Property) catalog.Property {
	if structured(p) {
		return *p.Items
	}
	return p
}

// fieldText says what a field is, or "" when the catalogue does not.
func fieldText(f catalog.Property) string {
	return stop(goNames.ReplaceAllString(f.Description, ""))
}

// fieldItems explains the fields of a JSON input, the needed ones first.
func fieldItems(p catalog.Property) []help.Block {
	var out []help.Block
	for _, n := range fieldNames(p) {
		f := p.Properties[n]
		note := ""
		if f.Type != "" {
			note = "(" + kind(f) + ")"
		}
		if slices.Contains(p.Required, n) {
			note = strings.TrimSpace(note + " [required]")
		}
		var body []help.Block
		if d := fieldText(f); d != "" {
			body = append(body, help.Para(d))
		}
		if len(f.Enum) > 0 {
			body = append(body, help.Para("One of: "+strings.Join(enum(f), ", ")+"."))
		}
		body = append(body, fieldItems(row(f))...)
		out = append(out, help.Item{Term: n, Note: note, Body: body})
	}
	return out
}

// goNames is a server comment that starts with the name of its Go field.
var goNames = regexp.MustCompile(`^[A-Z][a-z]+[A-Z]\w* (is|are) `)

func fieldNames(p catalog.Property) []string {
	var out []string
	for n, f := range p.Properties {
		if n != "account_id" || !strings.Contains(f.Description, "--account-id") {
			out = append(out, n)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := slices.Contains(p.Required, out[i]), slices.Contains(p.Required, out[j])
		if a != b {
			return a
		}
		return out[i] < out[j]
	})
	return out
}

// syntax is an outline of a JSON input.
func syntax(p catalog.Property, indent string) string {
	switch {
	case structured(p):
		return "[" + syntax(*p.Items, indent) + ", ...]"
	case p.Type == "array":
		return `["string", ...]`
	case p.Type == "integer", p.Type == "number":
		return "number"
	case p.Type == "boolean":
		return "true|false"
	case len(p.Enum) > 0:
		return `"` + strings.Join(enum(p), "|") + `"`
	case len(p.Properties) == 0:
		return `"string"`
	}
	var lines []string
	for _, n := range fieldNames(p) {
		lines = append(lines, indent+`  "`+n+`": `+syntax(p.Properties[n], indent+"  "))
	}
	return "{\n" + strings.Join(lines, ",\n") + "\n" + indent + "}"
}

var sentenceEnd = regexp.MustCompile(`[^.]\. +[A-Z\x60]`)

// paragraphs breaks a long description into a lead sentence and short
// paragraphs.
func paragraphs(s string) []help.Block {
	var out []help.Block
	for i, part := range strings.Split(s, "\n\n") {
		para := ""
		add := func(sentence string, lead bool) {
			if para != "" && len(para)+len(sentence) > 240 {
				out = append(out, help.Para(para))
				para = ""
			}
			para = strings.TrimSpace(para + " " + sentence)
			if lead {
				out = append(out, help.Para(para))
				para = ""
			}
		}
		firstOne := i == 0
		for {
			m := sentenceEnd.FindStringIndex(part)
			if m == nil {
				break
			}
			end := m[0] + strings.Index(part[m[0]:m[1]], ".") + 1 // the letter before the stop may be wider than a byte
			add(part[:end], firstOne)
			firstOne = false
			part = strings.TrimSpace(part[end:])
		}
		add(part, false)
		if para != "" {
			out = append(out, help.Para(para))
		}
	}
	return out
}

// exampleList is a command's examples, or one made from its required options.
func exampleList(t *catalog.Tool) []catalog.Example {
	list := t.Examples
	if len(list) == 0 {
		var args []string
		for _, in := range inputs(t) {
			if required(t, in) {
				args = append(args, strings.TrimSpace(option(t, in)+" "+sample(t, in)))
			}
		}
		list = []catalog.Example{{Title: t.Short(), Args: strings.Join(args, " ")}}
	}
	return list
}

func examples(t *catalog.Tool, path string) []help.Block {
	var out []help.Block
	for _, e := range exampleList(t) {
		out = append(out, help.Para(e.Title+":"), help.Code(commandLines(path, e.Args)))
	}
	return out
}

// sample is a made-up value for an example. Words in capitals are to be
// replaced.
func sample(t *catalog.Tool, in string) string {
	p := t.Input.Properties[in]
	if len(p.Enum) > 0 {
		return enum(p)[0]
	}
	known := map[string]string{
		"region": "ap-south-3", "zone": "ap-south-3a", "name": "web", "cidr": "10.0.0.0/16", "size_gb": "50", "port": "443", "protocol": "tcp",
		"source_address": "10.0.1.10", "dest_address": "10.0.2.20", "destination_cidr": "0.0.0.0/0", "country": "IN", "target_type": "nat_gateway",
		"billing_cycle": "hourly", "rule_number": "100", "port_from": "443", "port_to": "443", "direction": "inbound",
	}
	if v := known[in]; v != "" {
		return v
	}
	switch {
	case catalog.IsSecret(in), p.Type == "boolean":
		return ""
	case p.Type == "integer", p.Type == "number":
		return "1"
	case p.Type == "object", structured(p):
		return "file://" + in + ".json"
	case in == "id":
		if src, _ := t.Suggest(in); src != nil {
			// list-ssh-keys gives SSH_KEY_ID.
			what := strings.TrimSuffix(strings.TrimPrefix(src.Tool.Name, "list-"), "s")
			return strings.ToUpper(strings.ReplaceAll(what, "-", "_")) + "_ID"
		}
	case in == "instance_id":
		return "VM_ID"
	}
	return strings.ToUpper(strings.TrimSuffix(strings.ReplaceAll(in, "-", "_"), "s"))
}

// commandLines puts a long command on several lines, one option on each.
func commandLines(path, args string) string {
	line := strings.TrimSpace(path + " " + args)
	if len(line) <= 72 {
		return line
	}
	return path + strings.ReplaceAll(" "+args, " --", " \\\n    --")
}

// manPagesCmd writes the manual pages. The Makefile and the release use it.
func (a *App) manPagesCmd() *cobra.Command {
	var dir string
	c := &cobra.Command{
		Use: "man-pages", Hidden: true, Args: cobra.NoArgs, Short: "Write the manual pages for man",
		RunE: func(c *cobra.Command, _ []string) error {
			if dir == "" {
				return usage(fmt.Errorf("the folder to write to is missing: --dir"))
			}
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return fail(ExitError, err)
			}
			// Pages of commands that no longer exist must not stay behind.
			old, _ := filepath.Glob(filepath.Join(dir, brand.Binary+"-*.1"))
			for _, f := range old {
				_ = os.Remove(f)
			}
			n := 0
			var write func(*cobra.Command) error
			write = func(c *cobra.Command) error {
				if c.Hidden {
					return nil
				}
				p := a.helpPage(c)
				if err := os.WriteFile(filepath.Join(dir, p.ManName()+".1"), []byte(p.Man(a.Version)), 0o644); err != nil {
					return fail(ExitError, err)
				}
				n++
				for _, s := range c.Commands() {
					if err := write(s); err != nil {
						return err
					}
				}
				return nil
			}
			if err := write(c.Root()); err != nil {
				return err
			}
			a.say("Wrote %d manual pages to %s.", n, dir)
			return nil
		},
	}
	c.Flags().StringVar(&dir, "dir", "", "folder to write to")
	return c
}
