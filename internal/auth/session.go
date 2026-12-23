package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"
)

// stored is what the credential store holds for a profile. The endpoint is
// part of it so a key saved for one host is never sent to another because an
// environment variable or a flag changed the address.
type stored struct {
	Kind     string `json:"kind"`
	Secret   string `json:"secret"`
	Endpoint string `json:"endpoint"`
}

func credentialName(profile string) string { return "profile-" + profile }

func tokenName(endpoint string, c Credential) string {
	sum := sha256.Sum256([]byte(endpoint + "|" + c.Kind() + "|" + c.ID()))
	return "token-" + hex.EncodeToString(sum[:12])
}

// SaveCredential stores a profile's credential and notes in the profile where
// it went.
func SaveCredential(prefer, dir, name string, p *Profile, endpoint string, c Credential) error {
	raw, _ := json.Marshal(stored{Kind: c.Kind(), Secret: c.Marshal(), Endpoint: endpoint})
	st, err := SaveNew(prefer, dir, credentialName(name), string(raw))
	if err != nil {
		return fmt.Errorf("saving the key: %w", err)
	}
	p.CredentialKind, p.CredentialID, p.CredentialStore = c.Kind(), c.ID(), st.Kind()
	return nil
}

// LoadCredential reads a profile's credential for an endpoint.
func LoadCredential(dir, name string, p *Profile, endpoint string) (Credential, Store, error) {
	if p == nil || p.CredentialStore == "" {
		return nil, nil, ErrNoSecret
	}
	st, err := OpenStore(p.CredentialStore, dir)
	if err != nil {
		return nil, nil, err
	}
	raw, err := st.Get(credentialName(name))
	if err != nil {
		return nil, nil, err
	}
	var s stored
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		return nil, nil, fmt.Errorf("the stored key of profile %s is damaged; sign in again", name)
	}
	if s.Endpoint != endpoint {
		return nil, nil, fmt.Errorf("the key of profile %s was saved for %s and is not sent to %s; sign in again for that endpoint, or use another profile", name, s.Endpoint, endpoint)
	}
	c, err := ParseCredential(s.Kind, s.Secret)
	return c, st, err
}

// RemoveCredential deletes a profile's credential and its cached token.
func RemoveCredential(dir, name string, p *Profile, endpoint string) error {
	if p == nil || p.CredentialStore == "" {
		return nil
	}
	st, err := OpenStore(p.CredentialStore, dir)
	if err != nil {
		return err
	}
	if c, _, err := LoadCredential(dir, name, p, endpoint); err == nil {
		_ = st.Delete(tokenName(endpoint, c))
	}
	if err := st.Delete(credentialName(name)); err != nil {
		return err
	}
	p.CredentialKind, p.CredentialID, p.CredentialStore = "", "", ""
	return nil
}

// Session hands out bearer tokens for one credential.
type Session struct {
	Credential Credential
	Endpoint   string
	Post       PostFunc
	// Cache keeps tokens between commands. Nil keeps them in memory only,
	// which is what a key from the environment gets: CI leaves nothing behind.
	Cache Store
	// OnToken is told every token in use, so it can be redacted.
	OnToken func(string)

	current Token
}

// expirySlack renews a token before the server stops taking it.
const expirySlack = 60 * time.Second

func (t Token) usable() bool { return t.Value != "" && time.Until(t.Expires) > expirySlack }

// Token returns a valid token. fresh ignores any cached one: use it after the
// API answered 401.
func (s *Session) Token(ctx context.Context, fresh bool) (Token, error) {
	name := tokenName(s.Endpoint, s.Credential)
	if !fresh {
		if s.current.usable() {
			return s.current, nil
		}
		if s.Cache != nil {
			if raw, err := s.Cache.Get(name); err == nil {
				var t Token
				if json.Unmarshal([]byte(raw), &t) == nil && t.usable() {
					return s.use(t), nil
				}
			}
		}
	}
	t, err := s.Credential.Exchange(ctx, s.Post)
	if err != nil {
		return Token{}, err
	}
	if s.Cache != nil {
		raw, _ := json.Marshal(t)
		_ = s.Cache.Set(name, string(raw)) // only a cache: the next command signs in again
	}
	return s.use(t), nil
}

func (s *Session) use(t Token) Token {
	s.current = t
	if s.OnToken != nil {
		s.OnToken(t.Value)
	}
	return t
}
