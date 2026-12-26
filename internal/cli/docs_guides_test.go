package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const docsDir = "../../docs"

func readDocs(t *testing.T, name string, into any) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(docsDir, name))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, into); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}

func docsData(t *testing.T) docs {
	t.Helper()
	var d docs
	if err := json.Unmarshal([]byte(newPlatform(t).user(t).want(ExitOK, "docs-json").out), &d); err != nil {
		t.Fatal(err)
	}
	return d
}

// The site shows plain names, never raw ones: every command needs one.
func TestDocsTitles(t *testing.T) {
	var titles struct {
		Modules            map[string]string
		Sections, Commands map[string]map[string]string
		Setup              map[string]string
	}
	readDocs(t, "titles.json", &titles)
	same := func(what string, named map[string]string, want []string) {
		t.Helper()
		seen := map[string]bool{}
		for _, w := range want {
			switch title := named[w]; {
			case title == "":
				t.Errorf("titles.json: %s %q has no name", what, w)
			case seen[title]:
				t.Errorf("titles.json: two of %s are called %q", what, title)
			default:
				seen[title] = true
			}
		}
		for k := range named {
			if !slices.Contains(want, k) {
				t.Errorf("titles.json: %s %q does not exist", what, k)
			}
		}
	}
	d := docsData(t)
	var modules, setup []string
	for _, m := range d.Modules {
		modules = append(modules, m.ID)
		var sections, commands []string
		for _, s := range m.Sections {
			sections = append(sections, s.Title)
		}
		for _, c := range m.Commands {
			commands = append(commands, c.Name)
		}
		same(m.ID+" section", titles.Sections[m.ID], sections)
		same(m.ID+" command", titles.Commands[m.ID], commands)
	}
	for _, s := range d.Setup {
		setup = append(setup, s.Name)
	}
	same("module", titles.Modules, modules)
	same("setup command", titles.Setup, setup)
}

func TestDocsMenu(t *testing.T) {
	var menu []struct {
		Title  string
		Guides []string
	}
	readDocs(t, "menu.json", &menu)
	var listed, files []string
	for _, g := range menu {
		listed = append(listed, g.Guides...)
	}
	paths, _ := filepath.Glob(filepath.Join(docsDir, "*.mdx"))
	for _, p := range paths {
		files = append(files, strings.TrimSuffix(filepath.Base(p), ".mdx"))
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if !regexp.MustCompile(`\A---\ntitle: .+\ndescription: .+\n---\n`).Match(b) {
			t.Errorf("%s does not start with its title and description", filepath.Base(p))
		}
	}
	slices.Sort(listed)
	slices.Sort(files)
	if len(files) == 0 || !slices.Equal(listed, files) {
		t.Errorf("menu.json lists %v, the guides are %v", listed, files)
	}
}

var (
	docsFence       = regexp.MustCompile("(?ms)^```([a-z]*)[^\n]*\n(.*?)^```")
	docsInline      = regexp.MustCompile("`([^`\n]+)`")
	docsCommandLine = regexp.MustCompile(`(?:^|[\s"($])datadack((?: [a-z][a-z-]*)*)([^|;&)\n]*)`)
	docsOptionName  = regexp.MustCompile(`(?:^|\s)(--[a-z][a-z-]*)`)
)

// A guide may name only commands and options that exist.
func TestDocsGuides(t *testing.T) {
	d := docsData(t)
	everywhere := map[string]bool{"--help": true}
	for _, g := range d.GlobalOptions {
		everywhere[g.Name] = true
	}
	// What can follow "datadack", with its own options.
	known := map[string]map[string]bool{"": {}}
	all := map[string]bool{}
	add := func(line string, options []docsOption, own []docsEntry) {
		known[line] = map[string]bool{}
		for _, o := range options {
			known[line][o.Name], all[o.Name] = true, true
		}
		for _, o := range own {
			name := docsOptionName.FindString(o.Name)
			known[line][name], all[name] = true, true
		}
	}
	for _, m := range d.Modules {
		known[" "+m.ID] = map[string]bool{}
		for _, c := range m.Commands {
			add(" "+m.ID+" "+c.Name, c.Options, c.CommandOptions)
		}
	}
	for _, s := range d.Setup {
		add(" "+s.Name, s.Options, nil)
		for _, sub := range s.Commands {
			add(" "+s.Name+" "+sub.Name, sub.Options, nil)
		}
	}
	checked := 0
	check := func(file, code string) {
		for _, m := range docsCommandLine.FindAllStringSubmatch(strings.ReplaceAll(code, "\\\n", " "), -1) {
			checked++
			line, rest := m[1], m[2]
			line = strings.TrimSuffix(strings.TrimPrefix(line, " help"), " help")
			options, ok := known[line]
			if !ok {
				t.Errorf("%s: there is no command %q", file, "datadack"+line)
				continue
			}
			for _, o := range docsOptionName.FindAllStringSubmatch(rest, -1) {
				if !options[o[1]] && !everywhere[o[1]] {
					t.Errorf("%s: %q has no option %s", file, "datadack"+line, o[1])
				}
			}
		}
	}
	paths, _ := filepath.Glob(filepath.Join(docsDir, "*.mdx"))
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		file, text := filepath.Base(p), string(b)
		for _, m := range docsFence.FindAllStringSubmatch(text, -1) {
			if m[1] != "text" { // what a program prints
				check(file, m[2])
			}
		}
		for _, m := range docsInline.FindAllStringSubmatch(docsFence.ReplaceAllString(text, ""), -1) {
			check(file, m[1])
			if o := docsOptionName.FindStringSubmatch(m[1]); o != nil && strings.HasPrefix(m[1], "--") && !all[o[1]] && !everywhere[o[1]] {
				t.Errorf("%s: no command has the option %s", file, o[1])
			}
		}
	}
	if checked < 100 {
		t.Errorf("only %d commands were found in the guides", checked)
	}
}
