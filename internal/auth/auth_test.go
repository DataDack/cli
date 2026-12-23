package auth

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

const testKey = "sk_0123456789abcdef0123456789abcdef"

func TestCheckEndpoint(t *testing.T) {
	for in, want := range map[string]string{
		"https://console.datadack.cloud/": "https://console.datadack.cloud",
		"HTTPS://Example.com:8443":        "https://example.com:8443",
		"http://localhost:3000":           "http://localhost:3000",
		"http://127.0.0.1:3000":           "http://127.0.0.1:3000",
		"http://[::1]:3000":               "http://[::1]:3000",
		"http://example.com":              "",
		"http://localhost.evil.com":       "",
		"http://10.0.0.1":                 "",
		"https://user:pw@example.com":     "",
		"https://example.com/path":        "",
		"ftp://example.com":               "",
		"example.com":                     "",
	} {
		got, err := CheckEndpoint(in)
		if got != want || (want == "") != (err != nil) {
			t.Errorf("%s: %q %v, want %q", in, got, err, want)
		}
	}
}

func TestFileStoreIsPrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no mode bits")
	}
	dir := filepath.Join(t.TempDir(), "cfg")
	s := FileStore{Dir: filepath.Join(dir, "credentials")}
	if err := s.Set("a", "secret"); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]os.FileMode{dir: 0o700, s.Dir: 0o700, filepath.Join(s.Dir, "a"): 0o600} {
		st, err := os.Stat(p)
		if err != nil || st.Mode().Perm() != want {
			t.Errorf("%s: %v %v, want %o", p, st.Mode().Perm(), err, want)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(s.Dir, ".tmp-*")); len(left) != 0 {
		t.Errorf("temporary files left: %v", left)
	}
	if v, err := s.Get("a"); v != "secret" || err != nil {
		t.Errorf("got %q %v", v, err)
	}
	if _, err := s.Get("none"); !errors.Is(err, ErrNoSecret) {
		t.Errorf("missing: %v", err)
	}

	file := filepath.Join(s.Dir, "a")
	for _, mode := range []os.FileMode{0o640, 0o604, 0o620} {
		_ = os.Chmod(file, mode)
		if v, err := s.Get("a"); err == nil || v != "" {
			t.Errorf("mode %o was accepted", mode)
		}
	}
	_ = os.Chmod(file, 0o600)
	_ = os.Chmod(s.Dir, 0o755)
	if _, err := s.Get("a"); err == nil {
		t.Error("an open directory was accepted")
	}
	if err := s.Set("b", "x"); err == nil {
		t.Error("wrote into an open directory")
	}
	_ = os.Chmod(s.Dir, 0o700)
	if err := os.Symlink(file, filepath.Join(s.Dir, "link")); err == nil {
		if _, err := s.Get("link"); err == nil {
			t.Error("followed a symlink")
		}
	}
}

func TestKeysNeverPrint(t *testing.T) {
	k, err := NewAccessKey(testKey + "\n")
	if err != nil {
		t.Fatal(err)
	}
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	seed := base64.StdEncoding.EncodeToString(priv.Seed())
	s, err := NewSigningKey([]byte(seed))
	if err != nil {
		t.Fatal(err)
	}
	out := fmt.Sprintf("%v %+v %#v %s %v %+v %#v %s", k, k, k, k, s, s, s, s)
	if strings.Contains(out, testKey) || strings.Contains(out, seed) {
		t.Errorf("a key was printed: %s", out)
	}
	bad := "pk_verysecretvalue-that-is-wrong"
	if _, err := NewAccessKey(bad); err == nil || strings.Contains(err.Error(), bad) {
		t.Errorf("bad key: %v", err)
	}
}

func TestSigningKeyFormatsAndSignature(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	der, _ := x509.MarshalPKCS8PrivateKey(priv)
	k, err := NewSigningKey(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	if err != nil {
		t.Fatal(err)
	}
	again, err := ParseCredential(k.Kind(), k.Marshal())
	if err != nil || again.ID() != k.ID() {
		t.Fatalf("round trip: %v", err)
	}
	post := func(_ context.Context, path string, body any) (json.RawMessage, error) {
		m := body.(map[string]any)
		sig, _ := base64.StdEncoding.DecodeString(m["signature"].(string))
		msg := m["fingerprint"].(string) + ":" + strconv.FormatInt(m["timestamp"].(int64), 10)
		if path != "/api/v1/auth/keys/sts" || !ed25519.Verify(pub, []byte(msg), sig) {
			return nil, errors.New("bad signature")
		}
		return json.RawMessage(`{"access_token":"t","token_type":"Bearer","expires_in":900}`), nil
	}
	tok, err := k.Exchange(context.Background(), post)
	if err != nil || tok.Value != "t" || time.Until(tok.Expires) < 14*time.Minute {
		t.Errorf("%+v %v", tok, err)
	}
	if _, err := NewSigningKey([]byte("nonsense")); err == nil {
		t.Error("accepted nonsense")
	}
}

func TestStoredKeyStaysWithItsEndpoint(t *testing.T) {
	dir, p := filepath.Join(t.TempDir(), "c"), &Profile{}
	k, _ := NewAccessKey(testKey)
	if err := SaveCredential("file", dir, "default", p, "https://a.example", k); err != nil {
		t.Fatal(err)
	}
	if c, _, err := LoadCredential(dir, "default", p, "https://a.example"); err != nil || c.ID() != k.ID() {
		t.Fatalf("%v", err)
	}
	if _, _, err := LoadCredential(dir, "default", p, "https://evil.example"); err == nil {
		t.Error("the key would have gone to another host")
	}
	if err := RemoveCredential(dir, "default", p, "https://a.example"); err != nil || p.CredentialStore != "" {
		t.Errorf("remove: %v", err)
	}
	if left, _ := os.ReadDir(filepath.Join(dir, "credentials")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestBoundAccount(t *testing.T) {
	body := base64.RawURLEncoding.EncodeToString([]byte(`{"account_id":"acc-1"}`))
	if got := (Token{Value: "h." + body + ".s"}).BoundAccount(); got != "acc-1" {
		t.Errorf("got %q", got)
	}
	if got := (Token{Value: "opaque"}).BoundAccount(); got != "" {
		t.Errorf("got %q", got)
	}
}
