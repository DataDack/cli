// Package output prints results: tables for people, JSON for programs.
package output

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/DataDack/ddack-cli/internal/catalog"
)

// Options says how to print.
type Options struct {
	Format  string // table | json
	Columns []string
	Money   func(field string) catalog.Unit
}

const (
	maxColumns = 8
	maxCell    = 60
)

// Render writes v to w.
func Render(w io.Writer, v any, o Options) error {
	if o.Format == "json" {
		enc := json.NewEncoder(w)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		return enc.Encode(v)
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
	"id", "name", "code", "sku", "invoice_number", "month", "status", "state", "type", "entry_type", "action",
	"region", "zone", "cidr", "private_ip", "public_ip", "ip_address", "size_gb", "cpu_count", "memory_gb",
	"amount", "credits", "total", "total_amount", "cost", "balance", "balance_after", "price_hourly", "price_monthly",
	"price_per_gb_month", "price_per_gb_hour", "price_per_gb",
	"description", "billing_cycle", "created_at",
}

func columns(rows []map[string]any, want []string) []string {
	if len(want) > 0 {
		return want
	}
	has := map[string]bool{}
	for _, r := range rows {
		for k, v := range r {
			switch v.(type) {
			case nil, map[string]any, []any:
			default:
				if plain(v) != "" {
					has[k] = true
				}
			}
		}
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

func list(w io.Writer, items []any, o Options) error {
	if len(items) == 0 {
		return nil // the caller says "nothing found" on stderr
	}
	rows := make([]map[string]any, 0, len(items))
	for _, it := range items {
		m, ok := it.(map[string]any)
		if !ok {
			for _, x := range items {
				if _, err := fmt.Fprintln(w, Clean(plain(x))); err != nil {
					return err
				}
			}
			return nil
		}
		rows = append(rows, m)
	}
	cols := columns(rows, o.Columns)
	table := make([][]string, 0, len(rows)+1)
	head := make([]string, len(cols))
	for i, c := range cols {
		head[i] = strings.ToUpper(strings.ReplaceAll(catalog.Label(c), "_", " "))
	}
	table = append(table, head)
	for _, r := range rows {
		line := make([]string, len(cols))
		for i, c := range cols {
			line[i] = cell(c, r[c], o, len(o.Columns) == 0)
		}
		table = append(table, line)
	}
	return write(w, table)
}

func record(w io.Writer, m map[string]any, o Options) error {
	keys := make([]string, 0, len(m))
	if len(o.Columns) > 0 {
		keys = append(keys, o.Columns...)
	} else {
		rest := map[string]bool{}
		for k := range m {
			rest[k] = true
		}
		for _, k := range lead {
			if rest[k] {
				keys = append(keys, k)
				delete(rest, k)
			}
		}
		tail := make([]string, 0, len(rest))
		for k := range rest {
			tail = append(tail, k)
		}
		sort.Strings(tail)
		keys = append(keys, tail...)
	}
	table := make([][]string, 0, len(keys))
	for _, k := range keys {
		table = append(table, []string{catalog.Label(k), cell(k, m[k], o, false)})
	}
	return write(w, table)
}

func cell(field string, v any, o Options, shorten bool) string {
	s := ""
	if n, ok := v.(json.Number); ok && o.Money(field) != catalog.NotMoney {
		s = INR(n, o.Money(field))
	} else {
		s = Clean(plain(v))
	}
	if shorten && utf8.RuneCountInString(s) > maxCell {
		s = string([]rune(s)[:maxCell-1]) + "…"
	}
	return s
}

func write(w io.Writer, table [][]string) error {
	widths := map[int]int{}
	for _, r := range table {
		for i, c := range r {
			widths[i] = max(widths[i], utf8.RuneCountInString(c))
		}
	}
	for _, r := range table {
		var b strings.Builder
		for i, c := range r {
			b.WriteString(c)
			if i < len(r)-1 {
				b.WriteString(strings.Repeat(" ", widths[i]-utf8.RuneCountInString(c)+2))
			}
		}
		if _, err := fmt.Fprintln(w, strings.TrimRight(b.String(), " ")); err != nil {
			return err
		}
	}
	return nil
}

func plain(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case bool:
		return strconv.FormatBool(t)
	case json.Number:
		return t.String()
	case map[string]any, []any:
		var b strings.Builder
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(t)
		s := strings.TrimSpace(b.String())
		if s == "{}" || s == "[]" {
			return ""
		}
		return s
	default:
		return fmt.Sprint(t)
	}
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
