// Package output prints results: tables for people, JSON, YAML and text for programs.
package output

import (
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/mattn/go-runewidth"

	"github.com/DataDack/cli/internal/catalog"
	"github.com/DataDack/cli/internal/style"
)

// Options says how to print.
type Options struct {
	Format  string // one of Formats
	Columns []string
	Money   func(field string) catalog.Unit
	Style   style.Style
	// Width is the terminal's, or 0 when the output goes to a file or another
	// program. Only a terminal gets boxes, and only there are cells cut to fit.
	Width int
	// Note is told what was left out to fit.
	Note func(string)
}

// Formats are the values of --output.
var Formats = []string{"table", "json", "yaml", "text"}

const (
	maxColumns = 9
	maxCell    = 60
)

// Render writes v to w.
func Render(w io.Writer, v any, o Options) error {
	switch o.Format {
	case "json":
		enc := json.NewEncoder(w)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		return enc.Encode(v)
	case "yaml":
		return writeYAML(w, v)
	case "text":
		return writeText(w, v, o)
	}
	if o.Money == nil {
		o.Money = func(string) catalog.Unit { return catalog.NotMoney }
	}
	switch t := v.(type) {
	case nil:
		return nil
	case []any:
		return list(w, t, o)
	case map[string]any:
		if items, ok := Items(t); ok {
			return list(w, items, o)
		}
		return record(w, t, o)
	default:
		_, err := fmt.Fprintln(w, Clean(plain(v)))
		return err
	}
}

// Items finds the rows of a list answer that wraps them in an object.
func Items(m map[string]any) ([]any, bool) {
	for _, k := range []string{"items", "rows", "results"} {
		if l, ok := m[k].([]any); ok {
			return l, true
		}
	}
	return nil, false
}

// lead is the order columns are chosen in; the rest follow by name.
var lead = []string{
	"id", "uuid", "name", "code", "sku", "invoice_number", "month", "status", "state", "type", "entry_type", "action",
	"region", "zone", "cidr", "private_ip", "public_ip", "ip_address", "size_gb", "cpu_count", "memory_gb", "disk_size_gb",
	"amount", "credits", "total", "total_amount", "cost", "balance", "balance_after", "price_hourly", "price_monthly",
	"price_per_gb_month", "price_per_gb_hour", "price_per_gb",
	"description", "billing_cycle", "created_at",
}

// noise are fields that are the same in every row, or of use only to a program.
// --columns still shows them.
var noise = map[string]bool{"account_id": true, "user_id": true, "is_deleted": true, "event_id": true, "uuid": true, "tenant_serial": true, "typed_id": true}

func columns(rows []map[string]any, want []string) []string {
	if len(want) > 0 {
		return want
	}
	has := map[string]bool{}
	for _, r := range rows {
		for k, v := range r {
			if noise[k] {
				continue
			}
			switch v.(type) {
			case nil, map[string]any, []any:
			default:
				if plain(v) != "" {
					has[k] = true
				}
			}
		}
	}
	if zoned(rows) {
		delete(has, "region")
	}
	var out []string
	take := func(k string) {
		if has[k] && len(out) < maxColumns {
			out = append(out, k)
			delete(has, k)
		}
	}
	for _, k := range lead {
		take(k)
	}
	if len(out) < 4 { // an unfamiliar shape: show what there is
		rest := make([]string, 0, len(has))
		for k := range has {
			rest = append(rest, k)
		}
		sort.Strings(rest)
		for _, k := range rest {
			take(k)
		}
	}
	return out
}

// zoned reports rows whose zone already tells the region: ap-south-3a.
func zoned(rows []map[string]any) bool {
	for _, r := range rows {
		zone, region := plain(r["zone"]), plain(r["region"])
		if zone == "" || !strings.HasPrefix(zone, region) {
			return false
		}
	}
	return true
}

// maps returns the rows when all of them are objects.
func maps(items []any) ([]map[string]any, bool) {
	rows := make([]map[string]any, 0, len(items))
	for _, it := range items {
		m, ok := it.(map[string]any)
		if !ok {
			return nil, false
		}
		rows = append(rows, m)
	}
	return rows, true
}

func list(w io.Writer, items []any, o Options) error {
	if len(items) == 0 {
		return nil // the caller says "nothing found" on stderr
	}
	rows, ok := maps(items)
	if !ok {
		for _, x := range items {
			if _, err := fmt.Fprintln(w, Clean(plain(x))); err != nil {
				return err
			}
		}
		return nil
	}
	return write(w, newTable(rows, o), o)
}

// table is cells ready to print, column by column.
type table struct {
	cols []column
	rows int
}

type column struct {
	field, head string
	cells       []string
	width       int
	right       bool // numbers line up on the right
}

// short are headings that would be wider than what stands under them.
var short = map[string]string{"cpu_count": "CPU", "disk_size_gb": "DISK GB"}

func heading(field string) string {
	if h := short[field]; h != "" {
		return h
	}
	return strings.ToUpper(strings.ReplaceAll(catalog.Label(field), "_", " "))
}

func newTable(rows []map[string]any, o Options) table {
	t := table{rows: len(rows)}
	for _, f := range columns(rows, o.Columns) {
		c := column{field: f, head: heading(f), right: true}
		c.width = runewidth.StringWidth(c.head)
		for _, r := range rows {
			s := cell(f, r[f], o, len(o.Columns) == 0)
			if _, number := r[f].(json.Number); !number && s != none {
				c.right = false
			}
			c.width = max(c.width, runewidth.StringWidth(s))
			c.cells = append(c.cells, s)
		}
		t.cols = append(t.cols, c)
	}
	return t
}

// isID reports a field whose value is useless when cut.
func isID(field string) bool { return field == "id" || strings.HasSuffix(field, "_id") }

const narrow = 16 // a column is not cut below this

// fit makes the table no wider than the terminal: first by cutting long text,
// then, when nobody chose the columns, by leaving out the last ones.
func (t *table) fit(o Options) {
	total := func() int {
		n := 1
		for _, c := range t.cols {
			n += c.width + 3
		}
		return n
	}
	left := 0
	for total() > o.Width {
		over, wide := total()-o.Width, -1
		for i, c := range t.cols {
			if !isID(c.field) && c.width > max(narrow, runewidth.StringWidth(c.head)) && (wide < 0 || c.width > t.cols[wide].width) {
				wide = i
			}
		}
		if wide >= 0 {
			c := &t.cols[wide]
			c.width = max(c.width-over, narrow, runewidth.StringWidth(c.head))
			for i, s := range c.cells {
				c.cells[i] = runewidth.Truncate(s, c.width, "…")
			}
			continue
		}
		if len(o.Columns) > 0 || len(t.cols) <= 2 {
			break
		}
		t.cols = t.cols[:len(t.cols)-1]
		left++
	}
	if left > 0 && o.Note != nil {
		o.Note(fmt.Sprintf("%d more column%s did not fit; widen the terminal, choose with --columns, or use -o json.", left, plural(left)))
	}
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func (c column) pad(s string) string {
	gap := strings.Repeat(" ", max(0, c.width-runewidth.StringWidth(s)))
	if c.right {
		return gap + s
	}
	return s + gap
}

func write(w io.Writer, t table, o Options) error {
	var b strings.Builder
	boxed := o.Width > 0
	if boxed {
		t.fit(o)
	}
	rule := func(l, m, r string) {
		parts := make([]string, len(t.cols))
		for i, c := range t.cols {
			parts[i] = strings.Repeat("─", c.width+2)
		}
		b.WriteString(o.Style.Dim(l+strings.Join(parts, m)+r) + "\n")
	}
	row := func(text func(column) string) {
		parts := make([]string, len(t.cols))
		for i, c := range t.cols {
			parts[i] = text(c)
		}
		if !boxed {
			b.WriteString(strings.TrimRight(strings.Join(parts, "  "), " ") + "\n")
			return
		}
		bar := o.Style.Dim("│")
		b.WriteString(bar + " " + strings.Join(parts, " "+bar+" ") + " " + bar + "\n")
	}
	if boxed {
		rule("┌", "┬", "┐")
	}
	row(func(c column) string { return o.Style.Bold(c.pad(c.head)) })
	if boxed {
		rule("├", "┼", "┤")
	}
	for i := range t.rows {
		row(func(c column) string { return paint(c.field, c.pad(c.cells[i]), o) })
	}
	if boxed {
		rule("└", "┴", "┘")
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func paint(field, s string, o Options) string {
	if field == "status" || field == "state" || strings.HasSuffix(field, "_status") {
		return o.Style.Status(s)
	}
	return s
}

// order puts an object's fields the way people look for them.
func order(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for _, k := range lead {
		if _, ok := m[k]; ok {
			keys = append(keys, k)
		}
	}
	known := len(keys)
	for k := range m {
		if !slices.Contains(keys[:known], k) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys[known:])
	return keys
}

// record prints one object, a field per line. On a terminal the objects and
// lists inside it follow as parts of their own.
func record(w io.Writer, m map[string]any, o Options) error {
	keys := o.Columns
	if len(keys) == 0 {
		keys = order(m)
	}
	var flat, parts []string
	width := 0
	for _, k := range keys {
		if o.Width > 0 && nested(m[k]) {
			parts = append(parts, k)
			continue
		}
		flat = append(flat, k)
		width = max(width, runewidth.StringWidth(catalog.Label(k)))
	}
	var b strings.Builder
	for _, k := range flat {
		name := catalog.Label(k)
		gap := strings.Repeat(" ", width-runewidth.StringWidth(name)+2)
		b.WriteString(o.Style.Bold(name) + gap + paint(k, cell(k, m[k], o, false), o) + "\n")
	}
	if _, err := io.WriteString(w, b.String()); err != nil {
		return err
	}
	inner := o
	inner.Columns = nil
	for i, k := range parts {
		gap := "\n"
		if i == 0 && len(flat) == 0 {
			gap = ""
		}
		if _, err := fmt.Fprintf(w, "%s%s\n", gap, o.Style.Title(catalog.Label(k))); err != nil {
			return err
		}
		var err error
		if l, ok := m[k].([]any); ok {
			err = list(w, l, inner)
		} else {
			flatOnly := inner
			flatOnly.Width = 0 // one level is enough; deeper ones stay on one line
			err = record(w, m[k].(map[string]any), flatOnly)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// nested reports a value that needs more than one line.
func nested(v any) bool {
	switch t := v.(type) {
	case map[string]any:
		return len(t) > 0
	case []any:
		rows, ok := maps(t)
		return ok && len(rows) > 0 && len(columns(rows, nil)) > 0
	}
	return false
}

// none stands for a value that is not there, so columns can still be counted.
const none = "-"

var fraction = regexp.MustCompile(`^(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)\.\d+`)

func cell(field string, v any, o Options, shorten bool) string {
	s := ""
	if n, ok := v.(json.Number); ok && o.Money(field) != catalog.NotMoney {
		s = INR(n, o.Money(field))
	} else {
		s = fraction.ReplaceAllString(Clean(plain(v)), "$1")
	}
	if s == "" {
		return none
	}
	if shorten {
		return runewidth.Truncate(s, maxCell, "…")
	}
	return s
}

func plain(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		if strings.HasPrefix(t, "0001-01-01T") { // a time that was never set
			return ""
		}
		return t
	case bool:
		return strconv.FormatBool(t)
	case json.Number:
		return t.String()
	case []any:
		if len(t) > 0 && !slices.ContainsFunc(t, func(x any) bool {
			switch x.(type) {
			case map[string]any, []any:
				return true
			}
			return false
		}) {
			words := make([]string, len(t))
			for i, x := range t {
				words[i] = plain(x)
			}
			return strings.Join(words, ", ")
		}
		return compact(t)
	case map[string]any:
		return compact(t)
	default:
		return fmt.Sprint(t)
	}
}

// compact is JSON on one line, or "" when there is nothing in it.
func compact(v any) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	s := strings.TrimSpace(b.String())
	if s == "{}" || s == "[]" {
		return ""
	}
	return s
}

// Clean makes server text safe for a terminal: names and tags are typed by
// other people, and an escape sequence in one could rewrite the screen.
func Clean(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t' || r == '\r':
			return ' '
		case unicode.IsControl(r), unicode.Is(unicode.Bidi_Control, r):
			return -1
		}
		return r
	}, s)
}

// INR formats an amount as rupees with Indian digit grouping: ₹1,23,456.50.
// Rates keep up to six decimals so an hourly price is not rounded to ₹0.00.
func INR(n json.Number, unit catalog.Unit) string {
	f, err := n.Float64()
	if err != nil {
		return n.String()
	}
	if unit == catalog.Paise {
		f /= 100
	}
	s := strconv.FormatFloat(f, 'f', 6, 64)
	sign := ""
	if strings.HasPrefix(s, "-") {
		sign, s = "-", s[1:]
	}
	whole, frac, _ := strings.Cut(s, ".")
	for len(frac) > 2 && strings.HasSuffix(frac, "0") {
		frac = frac[:len(frac)-1]
	}
	if strings.Trim(whole+frac, "0") == "" {
		sign = ""
	}
	if len(whole) > 3 {
		headPart, tail := whole[:len(whole)-3], whole[len(whole)-3:]
		var groups []string
		for len(headPart) > 2 {
			groups = append([]string{headPart[len(headPart)-2:]}, groups...)
			headPart = headPart[:len(headPart)-2]
		}
		whole = strings.Join(append(append([]string{headPart}, groups...), tail), ",")
	}
	return sign + "₹" + whole + "." + frac
}
