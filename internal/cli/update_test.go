package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// laptop is a computer with an installed CLI, and a small copy of GitHub.
type laptop struct {
	t             *testing.T
	home, exe     string
	version       string // of the running command
	env           map[string]string
	url           string
	latest        string
	damaged       bool
	saysVersion   string // what the new command says it is, if not the truth
	pipe, noInput bool
	started       [][]string
}

func newLaptop(t *testing.T) *laptop {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the new command is a shell script here")
	}
	l := &laptop{t: t, home: t.TempDir(), version: "0.2.0", latest: "0.3.0", env: map[string]string{}}
	l.exe = filepath.Join(l.home, "bin", "ddc")
	for p, body := range map[string]string{
		l.exe: "old", l.share("man/man1/ddc.1"): "old", l.share("bash-completion/completions/ddc"): "old",
	} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	l.env["XDG_DATA_HOME"] = filepath.Join(l.home, "share")
	l.env["DATADACK_CONFIG_DIR"] = filepath.Join(l.home, "cfg")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/latest/download/checksums.txt" {
			http.Redirect(w, r, "/download/v"+l.latest+"/checksums.txt", http.StatusFound)
			return
		}
		for _, v := range []string{l.latest, "0.1.0"} {
			raw := l.archive(v)
			name := "ddc"
			if v == "0.1.0" {
				name = "datadack" // as it was
			}
			file := fmt.Sprintf("%s_%s_%s_%s.tar.gz", name, v, runtime.GOOS, runtime.GOARCH)
			switch r.URL.Path {
			case "/download/v" + v + "/checksums.txt":
				_, _ = fmt.Fprintf(w, "11  install.sh\n%x  %s\n", sha256.Sum256(raw), file)
				return
			case "/download/v" + v + "/" + file:
				if l.damaged {
					raw = append(raw, 0)
				}
				_, _ = w.Write(raw)
				return
			}
		}
		w.WriteHeader(404)
	}))
	t.Cleanup(srv.Close)
	l.url = srv.URL
	return l
}

func (l *laptop) share(p string) string { return filepath.Join(l.home, "share", p) }

func (l *laptop) archive(v string) []byte {
	says := v
	if l.saysVersion != "" {
		says = l.saysVersion
	}
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	w := tar.NewWriter(z)
	for _, f := range [][2]string{{"README.md", "x"}, {"ddc", "#!/bin/sh\necho \"DataDack CLI " + says + " $1\"\n"}, {"man/ddc.1", "new page"}} {
		_ = w.WriteHeader(&tar.Header{Name: f[0], Mode: 0o755, Size: int64(len(f[1])), Typeflag: tar.TypeReg})
		_, _ = io.WriteString(w, f[1])
	}
	_ = w.Close()
	_ = z.Close()
	return b.Bytes()
}

func (l *laptop) run(want int, args ...string) string {
	l.t.Helper()
	var out bytes.Buffer
	a := &App{Version: l.version, In: strings.NewReader(""), Out: &out, Err: &out, Interactive: !l.noInput, Width: 80,
		Getenv: func(k string) string { return l.env[k] }, Releases: l.url,
		Executable: func() (string, error) { return l.exe, nil },
		Detach:     func(_ string, args ...string) error { l.started = append(l.started, args); return nil },
	}
	if l.pipe {
		a.Width = 0
	}
	if code := a.Run(context.Background(), args); code != want {
		l.t.Fatalf("%v: exit %d, want %d\n%s", args, code, want, out.String())
	}
	return out.String()
}

func (l *laptop) installed(want string) {
	l.t.Helper()
	raw, err := os.ReadFile(l.exe)
	if err != nil || !strings.Contains(string(raw), want) {
		l.t.Errorf("the command is %q, want %q (%v)", raw, want, err)
	}
	left, _ := filepath.Glob(filepath.Join(filepath.Dir(l.exe), ".*"))
	if len(left) > 0 {
		l.t.Errorf("left behind: %v", left)
	}
}

func (l *laptop) aDayLater() {
	l.t.Helper()
	p := filepath.Join(l.home, "cfg", updateFile)
	raw, err := os.ReadFile(p)
	if err != nil {
		l.t.Fatal(err)
	}
	var s updateState
	if err := json.Unmarshal(raw, &s); err != nil {
		l.t.Fatal(err)
	}
	s.Checked, s.Told = s.Checked.Add(-25*time.Hour), s.Told.Add(-25*time.Hour)
	raw, _ = json.Marshal(s)
	if err := os.WriteFile(p, raw, 0o600); err != nil {
		l.t.Fatal(err)
	}
}

func TestUpdate(t *testing.T) {
	l := newLaptop(t)
	contains(t, l.run(ExitOK, "update", "--check"), "0.3.0 is available", "ddc update")
	contains(t, l.run(ExitOK, "update", "--check", "-o", "json"), `"update_available": true`, `"latest": "0.3.0"`)
	l.installed("old")
	contains(t, l.run(ExitOK, "update"), "0.2.0 to 0.3.0", "Done", changelog)
	l.installed("DataDack CLI 0.3.0")
	for p, want := range map[string]string{"man/man1/ddc.1": "new page", "bash-completion/completions/ddc": "0.3.0 completion"} {
		if raw, _ := os.ReadFile(l.share(p)); !strings.Contains(string(raw), want) {
			t.Errorf("%s is %q", p, raw)
		}
	}
	l.version = "0.3.0"
	contains(t, l.run(ExitOK, "update"), "already installed")
	contains(t, l.run(ExitOK, "update", "--check"), "is the latest")
	l.version = "0.4.0-dev" // never back by itself
	contains(t, l.run(ExitOK, "update"), "already installed")
	if len(l.started) > 0 {
		t.Error("update started a background check")
	}
}

func TestUpdateToAVersion(t *testing.T) {
	l := newLaptop(t)
	contains(t, l.run(ExitOK, "update", "--version", "v0.1.0"), "to 0.1.0", "has no update command", "--auto on")
	l.installed("DataDack CLI 0.1.0")
	l.version = "0.2.0"
	l.run(ExitOK, "update", "--background")
	l.installed("DataDack CLI 0.1.0") // it stays
	contains(t, l.run(ExitOK, "version"), "0.3.0 is available")
}

func TestUpdateRefuses(t *testing.T) {
	l := newLaptop(t)
	l.run(ExitNotFound, "update", "--version", "9.9.9")
	l.run(ExitUsage, "update", "--version", "../../x")
	l.run(ExitUsage, "update", "--version", "")
	l.run(ExitUsage, "update", "--check", "--version", "0.3.0")
	l.run(ExitUsage, "update", "--auto", "maybe")
	l.damaged = true
	contains(t, l.run(ExitError, "update"), "checksum", "nothing was changed")
	l.damaged, l.saysVersion = false, "6.6.6"
	contains(t, l.run(ExitError, "update"), "nothing was changed")
	l.saysVersion = ""
	l.installed("old")
	url := l.url
	l.url = "http://127.0.0.1:1"
	l.run(ExitUnavailable, "update")
	l.url = url
	if os.Geteuid() != 0 {
		dir := filepath.Dir(l.exe)
		_ = os.Chmod(dir, 0o555)
		contains(t, l.run(ExitError, "update"), "sudo ddc update")
		_ = os.Chmod(dir, 0o755)
	}
	l.installed("old")
}

func TestAutomaticUpdate(t *testing.T) {
	l := newLaptop(t)
	l.run(ExitOK, "version")
	l.run(ExitOK, "version")
	if len(l.started) != 1 || strings.Join(l.started[0], " ") != "update --background" {
		t.Fatalf("one check a day, got %v", l.started)
	}
	if out := l.run(ExitOK, "update", "--background"); out != "" {
		t.Errorf("the background spoke: %s", out)
	}
	l.installed("DataDack CLI 0.3.0")
	l.version = "0.3.0"
	contains(t, l.run(ExitOK, "version"), "was updated to 0.3.0", changelog)
	if out := l.run(ExitOK, "version"); strings.Contains(out, "updated") {
		t.Errorf("told twice: %s", out)
	}
	l.aDayLater()
	l.run(ExitUsage, "compute", "get-vm") // a failed command checks too
	if len(l.started) != 2 {
		t.Errorf("no check the next day: %v", l.started)
	}
}

func TestUpdateNotice(t *testing.T) {
	l := newLaptop(t)
	l.run(ExitOK, "update", "--auto", "notify")
	l.run(ExitOK, "update", "--background")
	l.installed("old")
	contains(t, l.run(ExitOK, "version"), "0.3.0 is available", "ddc update")
	if out := l.run(ExitOK, "version"); strings.Contains(out, "available") {
		t.Errorf("told twice in a day: %s", out)
	}
	l.aDayLater()
	contains(t, l.run(ExitOK, "version"), "0.3.0 is available")
}

func TestNoAutomaticUpdate(t *testing.T) {
	for name, set := range map[string]func(*laptop){
		"off":           func(l *laptop) { l.run(ExitOK, "update", "--auto", "off") },
		"off in env":    func(l *laptop) { l.env["DATADACK_AUTO_UPDATE"] = "off" },
		"a typo in env": func(l *laptop) { l.env["DATADACK_AUTO_UPDATE"] = "false" },
		"CI":            func(l *laptop) { l.env["CI"] = "true" },
		"a pipe":        func(l *laptop) { l.pipe = true },
		"no person":     func(l *laptop) { l.noInput = true },
		"a dev build":   func(l *laptop) { l.version = "0.2.0-dev" },
	} {
		t.Run(name, func(t *testing.T) {
			l := newLaptop(t)
			set(l)
			if out := l.run(ExitOK, "version"); len(l.started) > 0 || strings.Count(out, "\n") != 1 {
				t.Errorf("%v %q", l.started, out)
			}
		})
	}
}

// oldName makes the laptop one that 0.2.0 has just updated.
func (l *laptop) oldName() string {
	l.t.Helper()
	old := filepath.Join(l.home, "bin", "datadack")
	for from, to := range map[string]string{l.exe: old,
		l.share("bash-completion/completions/ddc"): l.share("bash-completion/completions/datadack")} {
		if err := os.Rename(from, to); err != nil {
			l.t.Fatal(err)
		}
	}
	if err := os.WriteFile(old, []byte("#!/bin/sh\necho \"new $1\"\n"), 0o755); err != nil {
		l.t.Fatal(err)
	}
	if err := os.WriteFile(l.share("man/man1/datadack-compute.1"), nil, 0o644); err != nil {
		l.t.Fatal(err)
	}
	l.exe, l.version = old, l.latest
	return old
}

func TestTakesTheNewName(t *testing.T) {
	for _, args := range [][]string{{"version"}, {"update"}} {
		l := newLaptop(t)
		old := l.oldName()
		contains(t, l.run(ExitOK, args...), "now called ddc", "datadack, still works")
		if to, err := os.Readlink(old); to != "ddc" {
			t.Errorf("the old name leads to %q %v", to, err)
		}
		l.exe = filepath.Join(l.home, "bin", "ddc") // what the link leads to
		l.installed("new $1")
		for _, n := range []string{"ddc", "datadack"} {
			if raw, _ := os.ReadFile(l.share("bash-completion/completions/" + n)); string(raw) != "new completion\n" {
				t.Errorf("suggestions of %s: %q", n, raw)
			}
		}
		if left, _ := filepath.Glob(l.share("man/man1/datadack*")); len(left) > 0 {
			t.Errorf("old pages are left: %v", left)
		}
		if out := l.run(ExitOK, "version"); strings.Contains(out, "now called") {
			t.Errorf("told twice: %s", out)
		}
	}
}

func TestKeepsTheOldName(t *testing.T) {
	l := newLaptop(t)
	old := l.oldName()
	l.pipe = true // a script
	l.run(ExitOK, "version")
	l.pipe = false
	ddc := filepath.Join(l.home, "bin", "ddc")
	if err := os.WriteFile(ddc, []byte("another program"), 0o755); err != nil {
		t.Fatal(err)
	}
	l.run(ExitOK, "version")
	if raw, _ := os.ReadFile(ddc); string(raw) != "another program" {
		t.Error("another program was overwritten")
	}
	if _, err := os.Readlink(old); err == nil {
		t.Error("the old command was replaced")
	}
}

func TestMovesTheSettings(t *testing.T) {
	l := newLaptop(t)
	delete(l.env, "DATADACK_CONFIG_DIR")
	t.Setenv("DATADACK_CONFIG_DIR", "")
	t.Setenv("HOME", l.home)
	l.pipe = true // scripts too
	was, is := filepath.Join(l.home, ".datadack"), filepath.Join(l.home, ".ddc")
	if err := os.MkdirAll(filepath.Join(was, "credentials"), 0o700); err != nil {
		t.Fatal(err)
	}
	for f, text := range map[string]string{"config.json": `{"profiles":{"default":{"output":"yaml"}}}`, "credentials/x": "secret"} {
		if err := os.WriteFile(filepath.Join(was, f), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	other := filepath.Join(l.home, "bin", "datadack") // a copy, as on Windows
	if err := os.WriteFile(other, []byte("#!/bin/sh\necho DataDack CLI 0.2.0\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Trying a new command, as an update does, reads the settings where they are.
	contains(t, l.run(ExitOK, "version"), "version: 0.2.0")
	l.run(ExitOK, "completion", "bash")
	if _, err := os.Stat(is); err == nil {
		t.Fatal("a trial run moved the settings")
	}
	contains(t, l.run(ExitOK, "configure", "--account-id", "acc-9"), "now in "+is)
	if _, err := os.Stat(was); err == nil {
		t.Error("the old folder is still there")
	}
	raw, _ := os.ReadFile(filepath.Join(is, "config.json"))
	contains(t, string(raw), "yaml", "acc-9")
	if raw, _ := os.ReadFile(filepath.Join(is, "credentials/x")); string(raw) != "secret" {
		t.Error("the sign-in did not move")
	}
	if raw, _ := os.ReadFile(other); string(raw) != "old" { // what l.exe holds
		t.Errorf("the other name is still the old version: %q", raw)
	}
	if out := l.run(ExitOK, "configure", "--account-id", "acc-9"); strings.Contains(out, "now in") {
		t.Errorf("told twice: %s", out)
	}
	// An old command that ran once more does not win over the new folder.
	if err := os.Mkdir(was, 0o700); err != nil {
		t.Fatal(err)
	}
	contains(t, l.run(ExitOK, "version"), "version: 0.2.0")
}

func TestNewSettingsFolder(t *testing.T) {
	l := newLaptop(t)
	delete(l.env, "DATADACK_CONFIG_DIR")
	t.Setenv("DATADACK_CONFIG_DIR", "")
	t.Setenv("HOME", l.home)
	l.run(ExitOK, "configure", "--account-id", "acc-1")
	if _, err := os.Stat(filepath.Join(l.home, ".ddc", "config.json")); err != nil {
		t.Error(err)
	}
}
