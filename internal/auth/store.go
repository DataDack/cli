package auth

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/zalando/go-keyring"
)

// ErrNoSecret is returned when a store has nothing under a name.
var ErrNoSecret = errors.New("not found")

// Store keeps secrets by name.
type Store interface {
	Kind() string // keychain | file
	Get(name string) (string, error)
	Set(name, value string) error
	Delete(name string) error
}

// OpenStore returns the store of the given kind.
func OpenStore(kind, dir string) (Store, error) {
	switch kind {
	case "keychain":
		return keychain{}, nil
	case "file":
		return FileStore{Dir: filepath.Join(dir, "credentials")}, nil
	}
	return nil, fmt.Errorf("unknown credential store %q (keychain or file)", kind)
}

// SaveNew stores a secret in the best place this machine has and returns that
// store. prefer is "", "keychain" or "file"; empty means the OS keychain when
// it works, else a private file.
func SaveNew(prefer, dir, name, value string) (Store, error) {
	file, _ := OpenStore("file", dir)
	switch prefer {
	case "file":
		return file, file.Set(name, value)
	case "keychain":
		return keychain{}, keychain{}.Set(name, value)
	case "":
	default:
		return nil, fmt.Errorf("unknown credential store %q (keychain or file)", prefer)
	}
	if keychainLikely() && (keychain{}).Set(name, value) == nil {
		return keychain{}, nil
	}
	return file, file.Set(name, value)
}

// ── OS keychain ─────────────────────────────────────────────────────────────
// macOS Keychain, Windows Credential Manager, or the Secret Service on Linux.

const keychainService = "datadack-cli"

// keychainTimeout leaves time to type a keychain password, and no more: a
// wedged D-Bus must not hang a command for ever.
const keychainTimeout = 60 * time.Second

type keychain struct{}

func (keychain) Kind() string { return "keychain" }

func (keychain) Get(name string) (string, error) {
	var v string
	err := within(func() (err error) { v, err = keyring.Get(keychainService, name); return })
	if errors.Is(err, keyring.ErrNotFound) {
		return "", ErrNoSecret
	}
	return v, err
}

func (keychain) Set(name, value string) error {
	return within(func() error { return keyring.Set(keychainService, name, value) })
}

func (keychain) Delete(name string) error {
	err := within(func() error { return keyring.Delete(keychainService, name) })
	if errors.Is(err, keyring.ErrNotFound) {
		return nil
	}
	return err
}

func within(f func() error) error {
	done := make(chan error, 1)
	go func() { done <- f() }()
	select {
	case err := <-done:
		return err
	case <-time.After(keychainTimeout):
		return errors.New("the OS keychain did not answer")
	}
}

// keychainLikely skips the keychain where nobody could unlock it: over SSH its
// window opens on the other computer's screen, if at all, and the command would
// wait the whole keychainTimeout for an answer. The same goes for a Linux
// machine with no desktop or no session bus.
func keychainLikely() bool {
	if os.Getenv("SSH_CONNECTION") != "" || os.Getenv("SSH_TTY") != "" {
		return false
	}
	if runtime.GOOS != "linux" {
		return true
	}
	desktop := os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != ""
	return desktop && os.Getenv("DBUS_SESSION_BUS_ADDRESS") != ""
}

// ── private files ───────────────────────────────────────────────────────────

// FileStore keeps one 0600 file per secret in a 0700 directory. One file each,
// so two commands running at once cannot lose each other's write.
type FileStore struct{ Dir string }

// Kind names the store.
func (FileStore) Kind() string { return "file" }

// Get reads a secret, refusing one other users could have read or replaced.
func (s FileStore) Get(name string) (string, error) {
	p := filepath.Join(s.Dir, name)
	if _, err := os.Lstat(p); errors.Is(err, fs.ErrNotExist) {
		return "", ErrNoSecret
	}
	if err := checkPrivate(s.Dir, true); err != nil {
		return "", err
	}
	if err := checkPrivate(p, false); err != nil {
		return "", err
	}
	raw, err := os.ReadFile(p)
	return string(raw), err
}

// Set writes a secret atomically.
func (s FileStore) Set(name, value string) error {
	if err := privateDir(filepath.Dir(s.Dir)); err != nil {
		return err
	}
	if err := privateDir(s.Dir); err != nil {
		return err
	}
	return writeAtomic(filepath.Join(s.Dir, name), []byte(value))
}

// Delete removes a secret; removing one that is not there is fine.
func (s FileStore) Delete(name string) error {
	err := os.Remove(filepath.Join(s.Dir, name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// checkPrivate refuses a path that group or others can touch, and a symlink.
// Windows has no mode bits; the user profile's own ACL protects the file.
func checkPrivate(p string, dir bool) error {
	st, err := os.Lstat(p)
	if err != nil {
		return err
	}
	if st.IsDir() != dir || (!dir && !st.Mode().IsRegular()) {
		return fmt.Errorf("%s is not a plain file or directory; refusing to use it", p)
	}
	if runtime.GOOS != "windows" && st.Mode().Perm()&0o077 != 0 {
		want := "600"
		if dir {
			want = "700"
		}
		return fmt.Errorf("%s can be read by other users (mode %04o); run: chmod %s %q", p, st.Mode().Perm(), want, p)
	}
	return nil
}

func privateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return checkPrivate(dir, true)
}

// writeAtomic writes a 0600 file by rename, so a crash leaves the old file or
// the new one and never half of either.
func writeAtomic(p string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(p), ".tmp-*") // created 0600
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, p)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}
