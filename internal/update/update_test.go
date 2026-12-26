package update

import (
	"archive/zip"
	"bytes"
	"testing"
)

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"0.2.0", "0.1.9", true}, {"0.10.0", "0.9.0", true}, {"1.0.0", "0.99.99", true},
		{"0.2.0", "0.2.0", false}, {"0.1.9", "0.2.0", false},
		{"0.2.0", "0.2.0-rc.1", true}, {"0.2.0-rc.1", "0.2.0", false}, {"0.2.0-rc.1", "0.1.0", true},
		{"", "0.1.0", false}, {"0.2.0", "", false}, {"nonsense", "0.1.0", false},
	} {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q, %q) = %v", c.a, c.b, got)
		}
	}
	for v, want := range map[string]bool{"0.2.0": true, "0.2.0-dev": false, "0.1.3-SNAPSHOT-abc": false, "": false} {
		if Released(v) != want {
			t.Errorf("Released(%q) = %v", v, !want)
		}
	}
	for _, v := range []string{"../1.2.0", "1.2", "1.2.0/x", "v1.2.0", "1.2.0-a/../b"} {
		if Valid(v) {
			t.Errorf("%q is taken for a version", v)
		}
	}
}

func TestUnpackZip(t *testing.T) {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, n := range []string{"README.md", "datadack.exe", "man/datadack.1", "man/../../evil.1"} {
		f, err := w.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write([]byte(n))
	}
	_ = w.Close()
	command, pages, err := unpack("x.zip", b.Bytes())
	if err != nil || string(command) != "datadack.exe" || len(pages) != 1 || pages["datadack.1"] == nil {
		t.Errorf("%q %v %v", command, pages, err)
	}
	if _, _, err := unpack("x.tar.gz", b.Bytes()); err == nil {
		t.Error("a zip was read as a tar.gz")
	}
}
