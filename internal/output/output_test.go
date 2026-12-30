package output

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mattn/go-runewidth"

	"github.com/DataDack/cli/internal/catalog"
)

func parse(t *testing.T, s string) any {
	t.Helper()
	d := json.NewDecoder(strings.NewReader(s))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func render(t *testing.T, v any, o Options) string {
	t.Helper()
	var b strings.Builder
	if err := Render(&b, v, o); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestINR(t *testing.T) {
	for _, c := range []struct {
		n    string
		unit catalog.Unit
		want string
	}{
		{"0", catalog.Rupees, "₹0.00"}, {"999", catalog.Rupees, "₹999.00"}, {"1000", catalog.Rupees, "₹1,000.00"},
		{"123456.5", catalog.Rupees, "₹1,23,456.50"}, {"12345678", catalog.Rupees, "₹1,23,45,678.00"},
		{"-1234.5", catalog.Rupees, "-₹1,234.50"}, {"0.0274", catalog.Rupees, "₹0.0274"}, {"118000", catalog.Paise, "₹1,180.00"},
	} {
		if got := INR(json.Number(c.n), c.unit); got != c.want {
			t.Errorf("%s: %s, want %s", c.n, got, c.want)
		}
	}
}

func TestMoneyUnits(t *testing.T) {
	top := catalog.Lookup("list-wallet-top-ups")
	got := render(t, parse(t, `[{"id":"p","credits":1000,"gst_amount":18000,"total_amount":118000}]`), Options{Columns: []string{"id", "credits", "gst_amount", "total_amount"}, Money: top.Money})
	want := "ID  WALLET VALUE  GST AMOUNT  TOTAL AMOUNT\np      ₹1,000.00     ₹180.00     ₹1,180.00\n"
	if got != want {
		t.Errorf("got\n%s", got)
	}
	// The same field name outside billing is not money.
	if u := catalog.Lookup("list-vms").Money("cost"); u != catalog.NotMoney {
		t.Error("cost of a VM row")
	}
}

func TestTableIsSafeForATerminal(t *testing.T) {
	got := render(t, parse(t, `[{"id":"1","name":"a\u001b[2Jb\nc\u202ed","tags":{"k":"v"}}]`), Options{})
	if got != "ID  NAME\n1   a[2Jb cd\n" {
		t.Errorf("%q", got)
	}
	if got := render(t, parse(t, `{"id":"1","tags":{"a":"<b>"}}`), Options{}); got != "id    1\ntags  {\"a\":\"<b>\"}\n" {
		t.Errorf("%q", got)
	}
}

func TestJSONKeepsNumbersAndNames(t *testing.T) {
	got := render(t, parse(t, `{"credits":12345678901234567890,"a":"<&>"}`), Options{Format: "json"})
	if got != "{\n  \"a\": \"<&>\",\n  \"credits\": 12345678901234567890\n}\n" {
		t.Errorf("%s", got)
	}
}

func TestQuery(t *testing.T) {
	v := parse(t, `{"items":[{"id":"a","n":{"x":1}},{"id":"b","n":{"x":2}}]}`)
	for q, want := range map[string]string{
		"items[0].id": `"a"`, "items[-1].id": `"b"`, "items[].id": `["a","b"]`, "items.id": `["a","b"]`,
		"items[].n.x": `[1,2]`, "items[9]": `null`, "none": `null`,
	} {
		got, err := Query(v, q)
		raw, _ := json.Marshal(got)
		if err != nil || string(raw) != want {
			t.Errorf("%s: %s %v, want %s", q, raw, err, want)
		}
	}
	for _, q := range []string{"items[", "items[x]", "[0]", ".a"} {
		if _, err := Query(v, q); err == nil {
			t.Errorf("%q was accepted", q)
		}
	}
}

func TestBoxFitsTheTerminal(t *testing.T) {
	rows := parse(t, `[
		{"id":"01a0de5c-afc0-7fbb-abd1-99d4c85e9eac","name":"web","status":"running","zone":"ap-south-3a","size_gb":20,"description":"a long description that does not fit on the line"},
		{"id":"01a0f6eb-a0c6-7645-bfac-dc80d8c213c0","name":"डेटाबेस 日本","status":"stopped","zone":"ap-south-3a","size_gb":1000,"description":null}]`)
	for _, width := range []int{200, 110, 80, 60} {
		note := ""
		out := render(t, rows, Options{Width: width, Note: func(s string) { note = s }})
		lines := strings.Split(strings.TrimSpace(out), "\n")
		for _, l := range lines {
			if w := runewidth.StringWidth(l); w > width || w != runewidth.StringWidth(lines[0]) {
				t.Errorf("width %d: a line is %d wide:\n%s", width, w, out)
				break
			}
		}
		if !strings.Contains(out, "01a0de5c-afc0-7fbb-abd1-99d4c85e9eac") {
			t.Errorf("width %d: an id was cut:\n%s", width, out)
		}
		if (width < 110) != (note != "") {
			t.Errorf("width %d: note %q", width, note)
		}
	}
	if out := render(t, rows, Options{Width: 200}); !strings.Contains(out, "│      20 │") || !strings.Contains(out, "│ -  ") {
		t.Errorf("numbers go right and a missing value is a dash:\n%s", out)
	}
	if out := render(t, rows, Options{Width: 200, Style: true}); !strings.Contains(out, "\x1b[32mrunning") {
		t.Errorf("no colour:\n%q", out)
	}
}

func TestRecordShowsWhatIsInside(t *testing.T) {
	v := parse(t, `{"id":"1","rules":[{"id":"r1","port":22}],"tags":{"env":"prod"},"ports":[1,2],"empty":[]}`)
	want := "id     1\nempty  -\nports  1, 2\n\nrules\n┌────┬──────┐\n│ ID │ PORT │\n├────┼──────┤\n│ r1 │   22 │\n└────┴──────┘\n\ntags\nenv  prod\n"
	if got := render(t, v, Options{Width: 80}); got != want {
		t.Errorf("got\n%s", got)
	}
	if got := render(t, v, Options{}); !strings.Contains(got, `rules  [{"id":"r1","port":22}]`) {
		t.Errorf("a program gets one line per field:\n%s", got)
	}
}

func TestTextAndYAML(t *testing.T) {
	v := parse(t, `[{"id":"1","name":"a\tb","amount":118000},{"id":"2","name":null,"amount":5}]`)
	paise := func(string) catalog.Unit { return catalog.Paise }
	if got := render(t, v, Options{Format: "text", Money: paise}); got != "1\ta b\t118000\n2\t-\t5\n" {
		t.Errorf("%q", got)
	}
	if got := render(t, parse(t, `["a","b"]`), Options{Format: "text"}); got != "a\nb\n" {
		t.Errorf("%q", got)
	}
	got := render(t, parse(t, `{"n":12345678901234567890,"s":"12","f":1.50,"x":null,"l":[{"a":true}]}`), Options{Format: "yaml"})
	if got != "f: 1.50\nl:\n  - a: true\n\"n\": 12345678901234567890\ns: \"12\"\nx: null\n" {
		t.Errorf("%s", got)
	}
}

func TestTheRegionIsLeftOutBesideItsZone(t *testing.T) {
	row := func(region, zone string) map[string]any {
		return map[string]any{"id": "1", "region": region, "zone": zone, "cpu_count": 2, "memory_gb": 4, "disk_size_gb": 30}
	}
	if got := strings.Join(columns([]map[string]any{row("r-1", "r-1a")}, nil), " "); got != "id zone cpu_count memory_gb disk_size_gb" {
		t.Error(got)
	}
	for _, r := range []map[string]any{row("r-1", ""), row("r-1", "other")} {
		if got := columns([]map[string]any{row("r-1", "r-1a"), r}, nil); got[1] != "region" {
			t.Errorf("%v", got)
		}
	}
}

func TestTimeNeverSet(t *testing.T) {
	if got := cell("created_at", "0001-01-01T00:00:00Z", Options{}, false); got != none {
		t.Errorf("a time that was never set shows as %q", got)
	}
}
