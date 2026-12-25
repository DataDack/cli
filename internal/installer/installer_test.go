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

const token = "gho_secret"

func archive(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	w := tar.NewWriter(z)
	for name, body := range map[string]string{"datadack": "#!/bin/sh\necho \"ran $*\"\n", "man/datadack.1": ".TH x\n"} {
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
	private, damaged bool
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
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if r.private && q.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(404)
			return
		}
		switch q.URL.Path {
		case "/repos/DataDack/cli/releases/latest", "/repos/DataDack/cli/releases/tags/v1.2.3":
			// The names before the files, and one that only ends the same.
			_, _ = fmt.Fprintf(w, `{"url":"%[1]s/repos/DataDack/cli/releases/9","tag_name": "v1.2.3","name":"DataDack CLI 1.2.3","author":{"url":"%[1]s/users/x"},"assets":[{"url":"%[1]s/repos/DataDack/cli/releases/assets/1","id":1,"name":"old-%[2]s","uploader":{"url":"u"}},{"url": "%[1]s/repos/DataDack/cli/releases/assets/2","id":2,"name": "%[2]s"},{"url":"%[1]s/repos/DataDack/cli/releases/assets/3","name":"checksums.txt"}]}`, srv.URL, file)
		case "/DataDack/cli/releases/latest":
			http.Redirect(w, q, "/DataDack/cli/releases/tag/v1.2.3", http.StatusFound)
		case "/DataDack/cli/releases/tag/v1.2.3":
		case "/repos/DataDack/cli/releases/assets/2", "/DataDack/cli/releases/download/v1.2.3/" + file:
			_, _ = w.Write(tgz)
		case "/repos/DataDack/cli/releases/assets/3", "/DataDack/cli/releases/download/v1.2.3/checksums.txt":
			_, _ = io.WriteString(w, sums)
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)

	raw, err := os.ReadFile("../../install.sh")
	if err != nil {
		t.Fatal(err)
	}
	script := strings.NewReplacer("API=https://api.github.com", "API="+srv.URL, "WEB=https://github.com", "WEB="+srv.URL,
		"have gh", "false").Replace(string(raw))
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
		"public":             {},
		"public, a version":  {env: []string{"DATADACK_VERSION=1.2.3"}},
		"private":            {private: true, env: []string{"GITHUB_TOKEN=" + token}},
		"private, a version": {private: true, env: []string{"GH_TOKEN=" + token, "DATADACK_VERSION=v1.2.3"}},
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
			if !strings.Contains(out, "Installing DataDack CLI 1.2.3 (") || !strings.Contains(out, "PATH=") || strings.Contains(out, token) {
				t.Errorf("%s", out)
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
		"private, not signed in": {run{private: true}, "gh auth login"},
		"private, wrong token":   {run{private: true, env: []string{"GITHUB_TOKEN=other"}}, "may not read DataDack/cli"},
		"a version there is not": {run{env: []string{"DATADACK_VERSION=9.9.9"}}, "could not download"},
		"the same, with a login": {run{private: true, env: []string{"GITHUB_TOKEN=" + token, "DATADACK_VERSION=9.9.9"}}, "no release was found"},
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
