package cli

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/DataDack/cli/internal/catalog"
	"github.com/DataDack/cli/internal/help"
)

// The documentation site's data. It comes from the same helpers as the help
// pages, so the two always say the same. Every list is made, never null.

type docs struct {
	Version       string         `json:"version"`
	GlobalOptions []docsGlobal   `json:"global_options"`
	Modules       []docsModule   `json:"modules"`
	Setup         []docsSetupCmd `json:"setup"`
}

type docsGlobal struct {
	Name  string `json:"name"`
	Short string `json:"short"` // "-o", or empty
	Text  string `json:"text"`
}

type docsModule struct {
	ID          string            `json:"id"`
	Title       string            `json:"title"`
	Description string            `json:"description"`
	Sections    []catalog.Section `json:"sections"`
	Commands    []docsCommand     `json:"commands"`
}

type docsCommand struct {
	Name           string        `json:"name"`
	Summary        string        `json:"summary"`
	Synopsis       string        `json:"synopsis"`
	Description    []string      `json:"description"`
	Options        []docsOption  `json:"options"`
	CommandOptions []docsEntry   `json:"command_options"`
	Examples       []docsExample `json:"examples"`
	Permission     string        `json:"permission"` // empty when not known
	SeeAlso        []docsRef     `json:"see_also"`
	Paid           bool          `json:"paid"`
	Confirm        bool          `json:"confirm"` // asks to type the resource's id
}

type docsOption struct {
	Name     string   `json:"name"`
	Type     string   `json:"type"`
	Required bool     `json:"required"`
	Help     []string `json:"help"`
	Values   []string `json:"values"`
	// A JSON input also has its fields and an outline of the JSON.
	Fields []docsField `json:"fields,omitempty"`
	Syntax string      `json:"syntax,omitempty"`
}

type docsField struct {
	Name     string      `json:"name"`
	Type     string      `json:"type"` // empty when the catalogue has none
	Required bool        `json:"required"`
	Help     []string    `json:"help"` // empty when the catalogue has none
	Values   []string    `json:"values"`
	Fields   []docsField `json:"fields,omitempty"`
}

type docsEntry struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

type docsExample struct {
	Title string `json:"title"`
	Code  string `json:"code"`
}

type docsRef struct {
	Module  string `json:"module"`
	Command string `json:"command"`
	Summary string `json:"summary"`
}

type docsSetupCmd struct {
	Name        string        `json:"name"`
	Summary     string        `json:"summary"`
	Synopsis    string        `json:"synopsis"`
	Description []docsBlock   `json:"description"`
	Options     []docsOption  `json:"options"`
	Examples    []docsExample `json:"examples"`
	// Commands are those under it, such as "bash" of completion.
	Commands []docsSetupCmd `json:"commands,omitempty"`
}

type docsBlock struct {
	Type string `json:"type"` // "text" or "code"
	Text string `json:"text"`
}

// docsJSONCmd prints the data of the documentation site.
func (a *App) docsJSONCmd() *cobra.Command {
	return &cobra.Command{
		Use: "docs-json", Hidden: true, Args: cobra.NoArgs, Short: "Print every command's help as JSON, for the documentation site",
		RunE: func(c *cobra.Command, _ []string) error {
			d, err := a.docs(c.Root())
			if err != nil {
				return fail(ExitError, err)
			}
			enc := json.NewEncoder(a.Out)
			enc.SetEscapeHTML(false)
			enc.SetIndent("", "  ")
			return fail(ExitError, enc.Encode(d))
		},
	}
}

func (a *App) docs(root *cobra.Command) (docs, error) {
	d := docs{Version: a.Version, GlobalOptions: []docsGlobal{}, Modules: []docsModule{}, Setup: []docsSetupCmd{}}
	root.PersistentFlags().VisitAll(func(f *pflag.Flag) {
		g := docsGlobal{Name: "--" + f.Name, Text: sentence(f.Usage)}
		if f.Shorthand != "" {
			g.Short = "-" + f.Shorthand
		}
		d.GlobalOptions = append(d.GlobalOptions, g)
	})
	for _, c := range root.Commands() {
		g := a.groups[c]
		switch {
		case c.Hidden:
		case g == nil:
			s, err := docsSetup(c)
			if err != nil {
				return d, err
			}
			d.Setup = append(d.Setup, s)
		default:
			m := docsModule{ID: g.Name, Title: g.Title, Description: catalog.CleanRefs(g.Description), Sections: g.Sections, Commands: []docsCommand{}}
			for _, sub := range c.Commands() {
				t := a.tools[sub]
				if t == nil {
					continue
				}
				one, err := docsTool(sub, t)
				if err != nil {
					return d, err
				}
				m.Commands = append(m.Commands, one)
			}
			d.Modules = append(d.Modules, m)
		}
	}
	return d, nil
}

func docsTool(c *cobra.Command, t *catalog.Tool) (docsCommand, error) {
	out := docsCommand{
		Name: t.Command(), Summary: t.Short(), Synopsis: toolSynopsis(c, t), Permission: t.Permission(),
		Paid: t.PaidNote() != "", Confirm: t.NeedsTypedConfirm(),
		Options: []docsOption{}, CommandOptions: []docsEntry{}, Examples: []docsExample{}, SeeAlso: []docsRef{},
	}
	var err error
	if out.Description, err = plainText(describe(t)); err != nil {
		return out, fmt.Errorf("%s: %w", c.CommandPath(), err)
	}
	for _, o := range toolOptions(t) {
		p := t.Input.Properties[o.in]
		d := docsOption{Name: o.name, Type: o.kind, Required: o.must, Values: enum(p), Fields: docsFields(row(p))}
		if d.Help, err = plainText(inputText(t, o.in, p, o.must)); err != nil {
			return out, fmt.Errorf("%s %s: %w", c.CommandPath(), o.name, err)
		}
		if len(d.Fields) > 0 {
			d.Syntax = syntax(p, "")
		}
		out.Options = append(out.Options, d)
	}
	own, _ := ownOptions(c)
	for _, e := range own {
		out.CommandOptions = append(out.CommandOptions, docsEntry(e))
	}
	for _, e := range exampleList(t) {
		out.Examples = append(out.Examples, docsExample{Title: e.Title, Code: commandLines(c.CommandPath(), e.Args)})
	}
	for _, o := range t.SeeAlso() {
		out.SeeAlso = append(out.SeeAlso, docsRef{Module: o.Group, Command: o.Command(), Summary: o.Short()})
	}
	return out, nil
}

func docsFields(p catalog.Property) []docsField {
	var out []docsField
	for _, n := range fieldNames(p) {
		f := p.Properties[n]
		d := docsField{Name: n, Required: slices.Contains(p.Required, n), Help: []string{}, Values: enum(f), Fields: docsFields(row(f))}
		if f.Type != "" {
			d.Type = kind(f)
		}
		if text := fieldText(f); text != "" {
			d.Help = append(d.Help, text)
		}
		out = append(out, d)
	}
	return out
}

// docsSetup is a command written by hand, with the ones under it.
func docsSetup(c *cobra.Command) (docsSetupCmd, error) {
	out := docsSetupCmd{Name: c.Name(), Summary: c.Short, Synopsis: plainSynopsis(c), Description: []docsBlock{}, Options: []docsOption{}, Examples: []docsExample{}}
	for _, b := range prose(first(c.Long, c.Short)) {
		switch b := b.(type) {
		case help.Para: // cobra's text on completion has Markdown headings
			out.Description = append(out.Description, docsBlock{"text", strings.TrimLeft(string(b), "# ")})
		case help.Code:
			out.Description = append(out.Description, docsBlock{"code", string(b)})
		default:
			return out, fmt.Errorf("%s: the description has a %T", c.CommandPath(), b)
		}
	}
	for _, o := range plainOptions(c) {
		out.Options = append(out.Options, docsOption{Name: o.name, Type: o.kind, Help: []string{o.text}, Values: []string{}})
	}
	// An example is a title that ends with a colon, and then the command.
	title := ""
	for _, b := range prose(c.Example) {
		switch b := b.(type) {
		case help.Para:
			title = strings.TrimSuffix(string(b), ":")
		case help.Code:
			out.Examples = append(out.Examples, docsExample{Title: title, Code: string(b)})
		}
	}
	for _, s := range c.Commands() {
		if s.Hidden {
			continue
		}
		sub, err := docsSetup(s)
		if err != nil {
			return out, err
		}
		out.Commands = append(out.Commands, sub)
	}
	return out, nil
}

// plainText is the paragraphs of a text that has nothing else, so nothing the
// help shows can go missing here unseen.
func plainText(blocks []help.Block) ([]string, error) {
	out := []string{}
	for _, b := range blocks {
		p, ok := b.(help.Para)
		if !ok {
			return nil, fmt.Errorf("the text has a %T", b)
		}
		out = append(out, string(p))
	}
	return out, nil
}
