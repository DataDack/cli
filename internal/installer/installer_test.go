// Package installer tests install.sh, with a small copy of GitHub.
package installer

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func archive(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	w := tar.NewWriter(z)
	for name, body := range map[string]string{"datadack": "#!/bin/sh\necho \"ran $*\"\n[ \"$1\" != update ] || echo \"$*\" >\"$HOME/asked\"\n", "man/datadack.1": ".TH x\n"} {
		if err := w.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(w, body)
	}
	_ = w.Close()
	_ = z.Close()
	return b.Bytes()
}

type run struct {
	damaged, noBuild bool
	env              []string
}

// install runs install.sh in an empty home and returns the home and the output.
func install(t *testing.T, r run) (string, string, error) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("install.sh is for Linux and macOS")
	}
	for _, need := range []string{"sh", "curl", "tar"} {
		if _, err := exec.LookPath(need); err != nil {
			t.Skip(err)
		}
	}
	file := fmt.Sprintf("datadack_1.2.3_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	tgz := archive(t)
	sums := fmt.Sprintf("%x  %s\n", sha256.Sum256(tgz), file)
	if r.damaged {
		tgz = append(tgz, 0)
	}
	if r.noBuild {
		sums = "00  datadack_1.2.3_plan9_mips.tar.gz\n"
	}
	const at = "/DataDack/cli/releases/"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		switch q.URL.Path {
		case at + "latest/download/checksums.txt":
			http.Redirect(w, q, at+"download/v1.2.3/checksums.txt", http.StatusFound)
		case at + "download/v1.2.3/checksums.txt":
			_, _ = io.WriteString(w, "11  install.sh\n22  datadack_1.2.3_other_arch.tar.gz\n"+sums)
		case at + "download/v1.2.3/" + file:
			_, _ = w.Write(tgz)
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)

	raw, err := os.ReadFile("../../install.sh")
	if err != nil {
		t.Fatal(err)
	}
	script := strings.Replace(string(raw), "RELEASES=https://github.com", "RELEASES="+srv.URL, 1)
	home := t.TempDir()
	cmd := exec.Command("sh")
	cmd.Stdin = strings.NewReader(script) // as in curl … | sh
	cmd.Env = append([]string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "TMPDIR=" + t.TempDir(),
		"DATADACK_INSTALL_DIR=" + home + "/.local/bin"}, r.env...)
	out, err := cmd.CombinedOutput()
	return home, string(out), err
}

func TestInstall(t *testing.T) {
	for name, r := range map[string]run{
		"the latest": {},
		"a version":  {env: []string{"DATADACK_VERSION=1.2.3"}},
		"with a v":   {env: []string{"DATADACK_VERSION=v1.2.3"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			home, out, err := install(t, r)
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if got, err := exec.Command(home+"/.local/bin/datadack", "version").Output(); string(got) != "ran version\n" {
				t.Errorf("%q %v", got, err)
			}
			if !strings.Contains(out, "Installing DataDack CLI 1.2.3 (") || !strings.Contains(out, "PATH=") {
				t.Errorf("%s", out)
			}
			// A chosen version is not updated by itself.
			asked, _ := os.ReadFile(home + "/asked")
			if want := map[bool]string{true: "update --auto notify\n"}[len(r.env) > 0]; string(asked) != want {
				t.Errorf("asked %q, want %q", asked, want)
			}
			if os.Geteuid() != 0 {
				for _, f := range []string{"man/man1/datadack.1", "bash-completion/completions/datadack"} {
					if _, err := os.Stat(filepath.Join(home, ".local/share", f)); err != nil {
						t.Error(err)
					}
				}
			}
		})
	}
}

func TestInstallRefuses(t *testing.T) {
	for name, c := range map[string]struct {
		run
		say string
	}{
		"a damaged file":         {run{damaged: true}, "does not match its checksum"},
		"no build for this one":  {run{noBuild: true}, "has no build for"},
		"a version there is not": {run{env: []string{"DATADACK_VERSION=9.9.9"}}, "release 9.9.9 was not found"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			home, out, err := install(t, c.run)
			if err == nil || !strings.Contains(out, c.say) {
				t.Errorf("%v\n%s", err, out)
			}
			if _, err := os.Stat(home + "/.local/bin/datadack"); err == nil {
				t.Error("it was installed all the same")
			}
		})
	}
}
