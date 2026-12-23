package output

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/DataDack/ddack-cli/internal/catalog"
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
	want := "ID  WALLET VALUE  GST AMOUNT  TOTAL AMOUNT\np   ₹1,000.00     ₹180.00     ₹1,180.00\n"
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
