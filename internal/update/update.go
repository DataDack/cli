// Package update finds a release of the CLI on GitHub and puts it in place of
// the running one. It trusts what install.sh and install.ps1 trust: HTTPS to
// GitHub, and the release's checksums.txt.
package update

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/DataDack/cli/internal/brand"
)

// Releases is where the CLI is published.
const Releases = "https://github.com/DataDack/cli/releases"

const maxDownload = 200 << 20

var (
	// ErrNoRelease: there is no release of that version.
	ErrNoRelease = errors.New("there is no such release")
	// ErrUnreachable: GitHub did not answer, or not as it should.
	ErrUnreachable = errors.New("the releases could not be read")
)

var versionShape = regexp.MustCompile(`^(\d{1,9})\.(\d{1,9})\.(\d{1,9})(?:-([0-9A-Za-z.-]+))?$`)

// Valid reports a version such as 1.2.0 or 1.2.0-rc.1.
func Valid(v string) bool { return versionShape.MatchString(v) }

// Released reports a version that people get, not a development build.
func Released(v string) bool {
	m := versionShape.FindStringSubmatch(v)
	return m != nil && m[4] == ""
}

// Newer reports that a comes after b. A pre-release comes before its release;
// two pre-releases of one version are not told apart.
func Newer(a, b string) bool {
	x, y := versionShape.FindStringSubmatch(a), versionShape.FindStringSubmatch(b)
	if x == nil || y == nil {
		return false
	}
	for i := 1; i <= 3; i++ {
		m, _ := strconv.Atoi(x[i])
		n, _ := strconv.Atoi(y[i])
		if c := cmp.Compare(m, n); c != 0 {
			return c > 0
		}
	}
	return x[4] == "" && y[4] != ""
}

// Source reads releases.
type Source struct {
	URL   string // Releases, or a test's server
	Agent string
}

// Release is one version's build for this system.
type Release struct {
	Version string
	file    string
	sum     string
}

func (s Source) get(ctx context.Context, name string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.URL+"/"+name, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", s.Agent)
	scheme := req.URL.Scheme
	client := &http.Client{CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if r.URL.Scheme != scheme || len(via) > 5 {
			return errors.New("refusing the redirect")
		}
		return nil
	}}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound {
		return nil, ErrNoRelease
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: GitHub answered %s", ErrUnreachable, resp.Status)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	if int64(len(raw)) > limit {
		return nil, fmt.Errorf("%s is too large", path.Base(name))
	}
	return raw, nil
}

// Find returns the build of a version, or of the latest one when it is empty.
func (s Source) Find(ctx context.Context, version string) (Release, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	from := "latest/download"
	if version != "" {
		if !Valid(version) {
			return Release{}, ErrNoRelease
		}
		from = "download/v" + version
	}
	raw, err := s.get(ctx, from+"/checksums.txt", 1<<20)
	if err != nil {
		return Release{}, err
	}
	end := "_" + runtime.GOOS + "_" + runtime.GOARCH + ".tar.gz"
	if runtime.GOOS == "windows" {
		end = "_" + runtime.GOOS + "_" + runtime.GOARCH + ".zip"
	}
	// The list of files also says which version is the latest. Releases before
	// 0.3.0 only have the old name.
	for _, name := range []string{brand.Binary, brand.OldBinary} {
		for _, line := range strings.Split(string(raw), "\n") {
			f := strings.Fields(line)
			if len(f) != 2 {
				continue
			}
			v, ok := strings.CutPrefix(f[1], name+"_")
			if v, ok2 := strings.CutSuffix(v, end); ok && ok2 && Valid(v) && (version == "" || v == version) {
				return Release{Version: v, file: f[1], sum: f[0]}, nil
			}
		}
	}
	return Release{}, fmt.Errorf("the release has no build for %s/%s", runtime.GOOS, runtime.GOARCH)
}

// Executable is the file of the running command, not a link to it.
func Executable() (string, error) {
	p, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(p)
}

// Install puts a release in place of the command at exe. When anything fails
// before the end, the old command stays. share is the folder with the manual
// pages and the bash suggestions, which are renewed if they are there.
func (s Source) Install(ctx context.Context, r Release, exe, share string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	st, err := os.Stat(exe)
	if err != nil {
		return err
	}
	// Beside the old one: a rename replaces it in one step, a folder that
	// cannot be written shows before the download, and /tmp may forbid running.
	tmp, err := os.CreateTemp(filepath.Dir(exe), "."+brand.Binary+"-*"+filepath.Ext(exe))
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	defer func() { _ = tmp.Close() }()

	raw, err := s.get(ctx, "download/v"+r.Version+"/"+r.file, maxDownload)
	if err != nil {
		return err
	}
	if sum := sha256.Sum256(raw); !strings.EqualFold(hex.EncodeToString(sum[:]), r.sum) {
		return fmt.Errorf("%s does not match its checksum; nothing was changed", r.file)
	}
	command, pages, err := unpack(r.file, raw)
	if err != nil {
		return fmt.Errorf("%s: %w; nothing was changed", r.file, err)
	}
	if _, err = tmp.Write(command); err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), st.Mode().Perm()|0o100)
	}
	if err != nil {
		return err
	}
	out, err := exec.CommandContext(ctx, tmp.Name(), "version").Output()
	if err != nil {
		return fmt.Errorf("the new version does not run here (%w); nothing was changed", err)
	}
	if !strings.Contains(string(out), r.Version) {
		return errors.New("the new command is not the version it should be; nothing was changed")
	}
	if err := replace(tmp.Name(), exe); err != nil {
		return err
	}
	MatchOtherName(exe)
	extras(ctx, exe, share, pages)
	return nil
}

// MatchOtherName makes the command's other name the same version, where it is a
// copy and not a link, as on Windows. Another program of that name is left alone.
func MatchOtherName(exe string) {
	dir, ext := filepath.Dir(exe), filepath.Ext(exe)
	name := brand.OldBinary
	if strings.TrimSuffix(filepath.Base(exe), ext) == brand.OldBinary {
		name = brand.Binary
	}
	other := filepath.Join(dir, name+ext)
	st, err := os.Lstat(other)
	if err != nil || !st.Mode().IsRegular() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, other, "version").Output()
	if err != nil || !strings.HasPrefix(string(out), "DataDack CLI ") {
		return
	}
	raw, err := os.ReadFile(exe)
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(dir, "."+brand.Binary+"-*"+ext)
	if err != nil {
		return
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, err = tmp.Write(raw)
	if cerr := tmp.Close(); err != nil || cerr != nil {
		return
	}
	if os.Chmod(tmp.Name(), st.Mode().Perm()) == nil {
		_ = replace(tmp.Name(), other)
	}
}

// extras renews what the installer added. It is a help, not a need.
func extras(ctx context.Context, exe, share string, pages map[string][]byte) {
	if share == "" {
		return
	}
	man := filepath.Join(share, "man", "man1")
	if exists(filepath.Join(man, brand.Binary+".1")) {
		for name, text := range pages {
			_ = os.WriteFile(filepath.Join(man, name), text, 0o644) //nolint:gosec // everyone may read a manual
		}
	}
	tab := filepath.Join(share, "bash-completion", "completions", brand.Binary)
	if exists(tab) {
		if script, err := exec.CommandContext(ctx, exe, "completion", "bash").Output(); err == nil {
			_ = os.WriteFile(tab, script, 0o644) //nolint:gosec // as above
		}
	}
}

// TakeNewName gives a command that is still installed as datadack its new name,
// beside it, and keeps the old one working. It reports whether it did: not when
// the command has the new name, or a file of that name is already there.
func TakeNewName(ctx context.Context, exe, share string) (bool, error) {
	dir, ext := filepath.Dir(exe), filepath.Ext(exe)
	to := filepath.Join(dir, brand.Binary+ext)
	if filepath.Base(exe) != brand.OldBinary+ext || exists(to) {
		return false, nil
	}
	raw, err := os.ReadFile(exe)
	if err != nil {
		return false, err
	}
	tmp, err := os.CreateTemp(dir, "."+brand.Binary+"-*"+ext)
	if err != nil {
		return false, err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, err = tmp.Write(raw)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), 0o755) //nolint:gosec // a command
	}
	if err == nil {
		err = os.Rename(tmp.Name(), to)
	}
	if err != nil {
		return false, err
	}
	// The old name becomes a link, so both are always the same version. Windows
	// gives links to administrators only; there it stays a command of its own.
	if runtime.GOOS != "windows" {
		link := tmp.Name() + ".link"
		if os.Symlink(brand.Binary, link) == nil && os.Rename(link, exe) != nil {
			_ = os.Remove(link)
		}
	}
	if share == "" {
		return true, nil
	}
	man := filepath.Join(share, "man", "man1")
	if exists(filepath.Join(man, brand.Binary+".1")) { // the update brought the new pages
		old, _ := filepath.Glob(filepath.Join(man, brand.OldBinary+"-*.1"))
		for _, p := range append(old, filepath.Join(man, brand.OldBinary+".1")) {
			_ = os.Remove(p)
		}
	}
	tab := filepath.Join(share, "bash-completion", "completions")
	if exists(filepath.Join(tab, brand.OldBinary)) {
		if script, err := exec.CommandContext(ctx, to, "completion", "bash").Output(); err == nil {
			for _, name := range []string{brand.Binary, brand.OldBinary} {
				_ = os.WriteFile(filepath.Join(tab, name), script, 0o644) //nolint:gosec // as above
			}
		}
	}
	return true, nil
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// unpack returns the command and the manual pages of an archive.
func unpack(name string, raw []byte) ([]byte, map[string][]byte, error) {
	var command []byte
	pages := map[string][]byte{}
	take := func(file string, r io.Reader) error {
		page := path.Dir(file) == "man" && path.Ext(file) == ".1"
		if name := strings.TrimSuffix(file, ".exe"); name != brand.Binary && name != brand.OldBinary && !page {
			return nil
		}
		b, err := io.ReadAll(io.LimitReader(r, maxDownload+1))
		if err != nil {
			return err
		}
		if len(b) > maxDownload {
			return errors.New("a file in it is too large")
		}
		if page {
			pages[path.Base(file)] = b
		} else {
			command = b
		}
		return nil
	}
	if strings.HasSuffix(name, ".zip") {
		z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			return nil, nil, err
		}
		for _, f := range z.File {
			r, err := f.Open()
			if err != nil {
				return nil, nil, err
			}
			err = take(f.Name, r)
			_ = r.Close()
			if err != nil {
				return nil, nil, err
			}
		}
	} else {
		z, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, nil, err
		}
		for t := tar.NewReader(z); ; {
			h, err := t.Next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return nil, nil, err
			}
			if h.Typeflag != tar.TypeReg {
				continue
			}
			if err := take(h.Name, t); err != nil {
				return nil, nil, err
			}
		}
	}
	if len(command) == 0 {
		return nil, nil, errors.New("the command is not in it")
	}
	return command, pages, nil
}
