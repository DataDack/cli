// Package help lays out help pages. One page is written once and rendered
// twice: for a terminal, and as a manual page for man.
//
// Text may mark a command with `backquotes`; options such as --name are found
// by themselves. Both are shown in bold.
package help

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/mattn/go-runewidth"

	"github.com/DataDack/ddack-cli/internal/style"
)

// Page is one help page.
type Page struct {
	Name     string // as typed: "datadack compute create-vm"
	Summary  string
	Sections []Section
}

// Section is a titled part of a page.
type Section struct {
	Title  string
	Blocks []Block
}

// Block is a part of a section: Para, Code, Bullets, List, Aligned or Item.
type Block interface {
	text(w *writer, indent int)
	roff(b *strings.Builder)
}

type (
	// Para is a paragraph; it is wrapped.
	Para string
	// Code is shown line by line as it is.
	Code string
	// Bullets are short values.
	Bullets []string
	// List is names with one line about each, in two columns.
	List []Entry
	// Aligned is a List whose second column starts where that of other lists
	// does: after Names characters.
	Aligned struct {
		List  List
		Names int
	}
	// Item is an option: its name, a note such as (string), and what it does.
	Item struct {
		Term, Note string
		Body       []Block
	}
)

// Entry is a line of a List.
type Entry struct{ Name, Text string }

// ManName is the page's name for man: datadack-compute-create-vm.
func (p Page) ManName() string { return strings.ReplaceAll(p.Name, " ", "-") }

const (
	margin = 2 // of a section's body
	step   = 4 // of what is inside it
	widest = 100
)

type writer struct {
	b     strings.Builder
	width int
	s     style.Style
}

func (w *writer) line(indent int, s string) {
	if s != "" {
		w.b.WriteString(strings.Repeat(" ", indent))
	}
	w.b.WriteString(s + "\n")
}

// Text renders the page for a terminal of the given width.
func (p Page) Text(width int, s style.Style) string {
	w := &writer{width: min(max(width, 40), widest), s: s}
	for i, sec := range p.Sections {
		if i > 0 {
			w.line(0, "")
		}
		w.line(0, s.Title(sec.Title))
		for j, b := range sec.Blocks {
			if j > 0 && !tight(sec.Blocks[j-1], b) {
				w.line(0, "")
			}
			b.text(w, margin)
		}
	}
	return w.b.String()
}

// tight keeps an example's title next to its command.
func tight(before, b Block) bool {
	p, ok := before.(Para)
	_, code := b.(Code)
	return ok && code && strings.HasSuffix(string(p), ":")
}

func (p Para) text(w *writer, indent int) {
	for _, l := range wrap(string(p), w.width-indent, w.s) {
		w.line(indent, l)
	}
}

func (c Code) text(w *writer, indent int) {
	for l := range strings.Lines(string(c)) {
		w.line(indent+2, strings.TrimRight(l, "\n"))
	}
}

func (b Bullets) text(w *writer, indent int) {
	for _, x := range b {
		for i, l := range wrap(x, w.width-indent-2, w.s) {
			lead := "  "
			if i == 0 {
				lead = "• "
			}
			w.line(indent, lead+l)
		}
	}
}

// Names is the width of the first column.
func (l List) Names() int {
	name := 0
	for _, e := range l {
		name = max(name, runewidth.StringWidth(e.Name))
	}
	return name
}

func (l List) text(w *writer, indent int) { Aligned{l, l.Names()}.text(w, indent) }
func (l List) roff(b *strings.Builder)    { Aligned{l, l.Names()}.roff(b) }

func (a Aligned) text(w *writer, indent int) {
	l, name := a.List, a.Names
	room := w.width - indent - name - 2
	for _, e := range l {
		pad := strings.Repeat(" ", name-runewidth.StringWidth(e.Name)+2)
		if room < 24 { // too narrow for two columns
			w.line(indent, w.s.Bold(e.Name))
			Para(e.Text).text(w, indent+step)
			continue
		}
		lines := wrap(e.Text, room, w.s)
		if len(lines) == 0 {
			w.line(indent, w.s.Bold(e.Name))
		}
		for i, t := range lines {
			if i == 0 {
				w.line(indent, w.s.Bold(e.Name)+pad+t)
			} else {
				w.line(indent+name+2, t)
			}
		}
	}
}

func (it Item) text(w *writer, indent int) {
	head := w.s.Bold(it.Term)
	if it.Note != "" {
		head += " " + w.s.Dim(it.Note)
	}
	w.line(indent, head)
	for i, b := range it.Body {
		if _, nested := b.(Item); i > 0 && !nested {
			w.line(0, "")
		}
		b.text(w, indent+step)
	}
}

var option = regexp.MustCompile("(^|[\\s(])(--?[a-z][a-z0-9-]*)")

// spans splits text into plain and bold parts; the bold ones are at odd places.
func spans(s string) []string {
	if strings.Count(s, "`")%2 != 0 {
		return []string{strings.ReplaceAll(s, "`", "'")}
	}
	parts := strings.Split(s, "`")
	var out []string
	for i, p := range parts {
		if i%2 == 1 {
			out = append(out, p)
			continue
		}
		rest := p
		plain := ""
		for {
			m := option.FindStringSubmatchIndex(rest)
			if m == nil {
				break
			}
			out = append(out, plain+rest[:m[4]], rest[m[4]:m[5]])
			plain, rest = "", rest[m[5]:]
		}
		out = append(out, plain+rest)
	}
	return out
}

// wrap breaks text into lines of at most width columns.
func wrap(s string, width int, st style.Style) []string {
	type word struct {
		shown string
		width int
	}
	var words []word
	open := false // the last word goes on in the next span
	for i, span := range spans(s) {
		for j, f := range strings.Split(strings.ReplaceAll(span, "\n", " "), " ") {
			if j > 0 {
				open = false
			}
			if f == "" {
				continue
			}
			shown := f
			if i%2 == 1 {
				shown = st.Bold(f)
			}
			if open && len(words) > 0 {
				words[len(words)-1].shown += shown
				words[len(words)-1].width += runewidth.StringWidth(f)
			} else {
				words = append(words, word{shown, runewidth.StringWidth(f)})
			}
			open = true
		}
	}
	var lines []string
	line, used := "", 0
	for _, w := range words {
		if used > 0 && used+1+w.width > width {
			lines = append(lines, line)
			line, used = "", 0
		}
		if used > 0 {
			line, used = line+" ", used+1
		}
		line, used = line+w.shown, used+w.width
	}
	if used > 0 {
		lines = append(lines, line)
	}
	return lines
}

// Man renders the page for man, in the roff language.
func (p Page) Man(version string) string {
	var b strings.Builder
	fmt.Fprintf(&b, ".TH \"%s\" \"1\" \"\" \"DataDack CLI %s\" \"DataDack CLI\"\n.nh\n.ds AD l\n.ad l\n", strings.ToUpper(escape(p.ManName())), escape(version))
	fmt.Fprintf(&b, ".SH NAME\n%s \\- %s\n", escape(p.ManName()), escape(p.Summary))
	for _, sec := range p.Sections {
		if sec.Title == "NAME" {
			continue
		}
		fmt.Fprintf(&b, ".SH %s\n", escape(sec.Title))
		for _, bl := range sec.Blocks {
			bl.roff(&b)
		}
	}
	return b.String()
}

// escape writes text in plain ASCII, which every man understands.
func escape(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\\':
			b.WriteString(`\e`)
		case r == '-':
			b.WriteString(`\-`)
		case r == '`':
			b.WriteByte('\'')
		case r > 126:
			fmt.Fprintf(&b, `\[u%04X]`, r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// inline is one line of roff text. \& stops a leading dot or quote from being
// read as a command.
func inline(s string) string {
	var b strings.Builder
	b.WriteString(`\&`)
	for i, span := range spans(strings.ReplaceAll(s, "\n", " ")) {
		if i%2 == 1 {
			b.WriteString(`\fB` + escape(span) + `\fR`)
		} else {
			b.WriteString(escape(span))
		}
	}
	return b.String()
}

func (p Para) roff(b *strings.Builder) { fmt.Fprintf(b, ".PP\n%s\n", inline(string(p))) }

func (c Code) roff(b *strings.Builder) {
	b.WriteString(".PP\n.RS 4\n.nf\n")
	for l := range strings.Lines(string(c)) {
		b.WriteString(`\&` + escape(strings.TrimRight(l, "\n")) + "\n")
	}
	b.WriteString(".fi\n.RE\n")
}

func (l Bullets) roff(b *strings.Builder) {
	for _, x := range l {
		fmt.Fprintf(b, ".IP \\(bu 2\n%s\n", inline(x))
	}
}

func (a Aligned) roff(b *strings.Builder) {
	l, name := a.List, a.Names
	for i, e := range l {
		if i > 0 {
			b.WriteString(".PD 0\n")
		}
		fmt.Fprintf(b, ".TP %d\n\\fB%s\\fR\n%s\n", name+2, escape(e.Name), inline(e.Text))
	}
	b.WriteString(".PD\n")
}

func (it Item) roff(b *strings.Builder) {
	fmt.Fprintf(b, ".PP\n\\fB%s\\fR %s\n.RS 4\n", escape(it.Term), escape(it.Note))
	for i, bl := range it.Body {
		if p, ok := bl.(Para); ok && i == 0 {
			b.WriteString(inline(string(p)) + "\n")
			continue
		}
		bl.roff(b)
	}
	b.WriteString(".RE\n")
}
