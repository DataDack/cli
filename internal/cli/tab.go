package cli

import (
	_ "embed"
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// Bash's list of suggestions. cobra's script prints a flat list with the texts
// in brackets; tab.bash, added to its end, replaces that part and asks for
// headings with DATADACK_TAB. Other shells draw their own lists.

//go:embed tab.bash
var tabBash string

func init() {
	// Commands are listed in the order they are added: by section, not by name.
	cobra.EnableCommandSorting = false
}

func ownBashScript(completion *cobra.Command) {
	for _, c := range completion.Commands() {
		if c.Name() != "bash" {
			continue
		}
		c.RunE = func(c *cobra.Command, _ []string) error {
			out := c.OutOrStdout()
			if plain, _ := c.Flags().GetBool("no-descriptions"); plain {
				return fail(ExitError, c.Root().GenBashCompletionV2(out, false))
			}
			if err := c.Root().GenBashCompletionV2(out, true); err != nil {
				return fail(ExitError, err)
			}
			_, err := io.WriteString(out, tabBash)
			return fail(ExitError, err)
		}
	}
}

// headings reports that the shell asking for suggestions shows headings.
func (a *App) headings() bool { return a.Getenv("DATADACK_TAB") == "bash" }

// under puts a suggestion's text under a heading.
func under(heading, text string) string { return capitals(heading) + "\t" + text }

// about is an option's text in a list of suggestions.
func (a *App) about(f *pflag.Flag) string {
	if a.headings() {
		return f.Usage // tabSections made it ready
	}
	return brief(f.Usage)
}

// howGiven are the notes on how to type a value, which say less than what comes
// after them.
var howGiven = regexp.MustCompile(`^(repeat for more than one|read it from a hidden prompt or stdin|JSON(?: list)?, or file://PATH)\. (\S)`)

// aboutOption is an option's help as one line that starts with a capital.
func aboutOption(usage string) string {
	s := brief(howGiven.ReplaceAllString(usage, "$2"))
	word, _, _ := strings.Cut(s, " ")
	if word == "" {
		return s
	}
	if strings.IndexFunc(word, func(r rune) bool { return r < 'a' || r > 'z' }) >= 0 {
		return s // a name or a value, such as cloud-init
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// tabSections writes the options of the command being typed, and puts commands
// and options under headings. It is for a tab press only.
func (a *App) tabSections(root *cobra.Command, args []string) {
	if !a.tab {
		return
	}
	typed := func(c *cobra.Command) bool {
		return slices.Contains(args, c.Name()) && slices.Contains(args, c.Parent().Name())
	}
	for c, t := range a.tools {
		if typed(c) {
			explainFlags(c, t)
		}
	}
	if !a.headings() {
		return
	}
	root.PersistentFlags().VisitAll(func(f *pflag.Flag) { f.Usage = under("Global options", aboutOption(f.Usage)) })
	for _, c := range root.Commands() {
		optionSections(c)
		c.Short = under(c.GroupID, c.Short)
		if g := a.groups[c]; g != nil {
			for _, s := range c.Commands() {
				if typed(s) {
					optionSections(s)
				}
				title, _ := g.Section(s.Name())
				s.Short = under(title, s.Short)
			}
		}
	}
}

func optionSections(c *cobra.Command) {
	c.InitDefaultHelpFlag()
	c.LocalNonPersistentFlags().VisitAll(func(f *pflag.Flag) {
		text, required := strings.CutPrefix(f.Usage, "(required) ")
		switch {
		case f.Name == "help":
			f.Usage = under("Global options", "Show the help page")
		case required:
			f.Usage = under("Required", aboutOption(text))
		default:
			f.Usage = under("Options", aboutOption(text))
		}
	})
}

// isTab reports that a shell is asking for suggestions.
func isTab(args []string) bool {
	return slices.Contains([]string{cobra.ShellCompRequestCmd, cobra.ShellCompNoDescRequestCmd}, append(args, "")[0])
}
