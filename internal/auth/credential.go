package auth

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Credential is a way to sign in: something that can be exchanged for a
// short-lived bearer token.
type Credential interface {
	Kind() string
	// ID is the public part: safe to print and to use as a cache key.
	ID() string
	// Exchange gets a new token. post sends a JSON body to an API path without
	// any Authorization header and returns the envelope's data.
	Exchange(ctx context.Context, post PostFunc) (Token, error)
	// Marshal is the secret to store.
	Marshal() string
}

// PostFunc sends an unauthenticated JSON POST to the API.
type PostFunc func(ctx context.Context, path string, body any) (json.RawMessage, error)

// Token is a short-lived bearer token.
type Token struct {
	Value   string    `json:"value"`
	Expires time.Time `json:"expires"`
}

const (
	// KindAccessKey is an sk_ access key.
	KindAccessKey = "access_key"
	// KindSigningKey is an Ed25519 key registered under Security credentials.
	KindSigningKey = "signing_key"

	accessKeyPrefix    = "sk_"
	accessKeyPublicLen = 10 // the part the console shows
)

// ParseCredential reads back what Marshal wrote.
func ParseCredential(kind, secret string) (Credential, error) {
	switch kind {
	case KindAccessKey:
		return NewAccessKey(secret)
	case KindSigningKey:
		return NewSigningKey([]byte(secret))
	case KindBrowser:
		return parseBrowser(secret)
	}
	return nil, fmt.Errorf("unknown credential kind %q", kind)
}

// AccessKey is an sk_ key.
type AccessKey struct{ secret string }

// NewAccessKey checks the key's shape. The error never repeats the input.
func NewAccessKey(s string) (AccessKey, error) {
	s = strings.TrimSpace(s)
	if IsAccessKeyID(s) {
		return AccessKey{}, errors.New("that is the key's ID: use its secret, the longer sk_ value shown once when you create the key")
	}
	if !strings.HasPrefix(s, accessKeyPrefix) || len(s) < accessKeyPublicLen+16 || strings.ContainsAny(s, " \t\r\n") {
		return AccessKey{}, errors.New("that is not a DataDack access key: it starts with sk_ and is shown once when you create it")
	}
	return AccessKey{s}, nil
}

// IsAccessKeyID reports whether s looks like the public part of an access key.
func IsAccessKeyID(s string) bool {
	return strings.HasPrefix(s, accessKeyPrefix) && len(s) == accessKeyPublicLen
}

// Kind is access_key.
func (AccessKey) Kind() string { return KindAccessKey }

// ID is the key's public prefix.
func (k AccessKey) ID() string { return k.secret[:accessKeyPublicLen] }

// Marshal returns the secret.
func (k AccessKey) Marshal() string { return k.secret }

// String keeps the secret out of any formatted output.
func (k AccessKey) String() string { return k.ID() + "…" }

// GoString does the same for %#v.
func (k AccessKey) GoString() string { return k.String() }

// Exchange trades the key pair for a token.
func (k AccessKey) Exchange(ctx context.Context, post PostFunc) (Token, error) {
	return exchange(ctx, post, "/api/v1/auth/keys/token",
		map[string]any{"access_key_id": k.ID(), "secret_access_key": k.secret})
}

// SigningKey is an Ed25519 private key. The key never leaves this machine:
// only a signature over "<fingerprint>:<time>" is sent.
type SigningKey struct {
	key         ed25519.PrivateKey
	fingerprint string
	now         func() time.Time
}

// NewSigningKey reads a PKCS#8 PEM key or a base64 32-byte seed.
func NewSigningKey(raw []byte) (SigningKey, error) {
	bad := errors.New("that is not an Ed25519 private key (PKCS#8 PEM, or a base64 32-byte seed)")
	var priv ed25519.PrivateKey
	if block, _ := pem.Decode(raw); block != nil {
		parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return SigningKey{}, bad
		}
		k, ok := parsed.(ed25519.PrivateKey)
		if !ok {
			return SigningKey{}, bad
		}
		priv = k
	} else {
		seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
		if err != nil || len(seed) != ed25519.SeedSize {
			return SigningKey{}, bad
		}
		priv = ed25519.NewKeyFromSeed(seed)
	}
	sum := sha256.Sum256(priv.Public().(ed25519.PublicKey))
	return SigningKey{key: priv, fingerprint: hex.EncodeToString(sum[:]), now: time.Now}, nil
}

// Kind is signing_key.
func (SigningKey) Kind() string { return KindSigningKey }

// ID is the public key's SHA-256 fingerprint.
func (k SigningKey) ID() string { return k.fingerprint }

// Marshal returns the seed in base64.
func (k SigningKey) Marshal() string { return base64.StdEncoding.EncodeToString(k.key.Seed()) }

// String keeps the key out of any formatted output.
func (k SigningKey) String() string { return "ed25519:" + k.fingerprint[:16] + "…" }

// GoString does the same for %#v.
func (k SigningKey) GoString() string { return k.String() }

// Exchange signs the current time and trades the signature for a token.
func (k SigningKey) Exchange(ctx context.Context, post PostFunc) (Token, error) {
	ts := k.now().Unix()
	sig := ed25519.Sign(k.key, []byte(k.fingerprint+":"+strconv.FormatInt(ts, 10)))
	return exchange(ctx, post, "/api/v1/auth/keys/sts", map[string]any{
		"fingerprint": k.fingerprint, "timestamp": ts, "signature": base64.StdEncoding.EncodeToString(sig),
	})
}

func exchange(ctx context.Context, post PostFunc, path string, body any) (Token, error) {
	started := time.Now()
	raw, err := post(ctx, path, body)
	if err != nil {
		return Token{}, err
	}
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.AccessToken == "" {
		return Token{}, errors.New("the sign-in answer held no token")
	}
	return Token{Value: out.AccessToken, Expires: started.Add(time.Duration(out.ExpiresIn) * time.Second)}, nil
}

// BoundAccount reads the account a token is pinned to, or "".
func (t Token) BoundAccount() string { return t.claims().AccountID }

// Email reads who the token acts as, or "".
func (t Token) Email() string { return t.claims().Email }

type claims struct {
	AccountID    string `json:"account_id"`
	CredentialID string `json:"cred_id"`
	Email        string `json:"email"`
}

// claims reads the token without verifying it: the server does that, and these
// only pick defaults and say who is signed in.
func (t Token) claims() (c claims) {
	parts := strings.Split(t.Value, ".")
	if len(parts) != 3 {
		return c
	}
	if raw, err := base64.RawURLEncoding.DecodeString(parts[1]); err == nil {
		_ = json.Unmarshal(raw, &c)
	}
	return c
}
