// Package api sends requests to the platform API.
package api

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// codeInFlight is the server's refusal of a key whose first request has not
// finished: the one conflict worth repeating.
const codeInFlight = "IdempotencyKeyInFlight"

const (
	maxResponse    = 64 << 20
	maxAttempts    = 4
	maxRetryAfter  = 60 * time.Second
	requestTimeout = 120 * time.Second
)

// Client talks to one endpoint.
type Client struct {
	Endpoint  string
	UserAgent string
	// Token returns a bearer token; fresh asks for a new one after a 401.
	Token func(ctx context.Context, fresh bool) (string, error)
	// Debug, when set, gets one line per attempt: method, path, status, time
	// and request id. Never a header or a body.
	Debug func(string)
	// Note tells the person something, such as a wait before a retry.
	Note func(string)

	// Sleep is replaced in tests.
	Sleep func(ctx context.Context, d time.Duration) error

	http *http.Client
}

// New builds a client for a checked endpoint.
func New(endpoint, userAgent string) *Client {
	return &Client{
		Endpoint: endpoint, UserAgent: userAgent, Sleep: sleep,
		http: &http.Client{
			Timeout: requestTimeout,
			// The API never redirects. Following one could carry a token or a
			// key exchange to another host, so none is followed.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Request is one call.
type Request struct {
	Method, Path string
	Headers      map[string]string
	Body         []byte
	Account      string
	// Write: the call changes something. It is retried only when SafeToRetry
	// says the server honours the key. Then it also gets an IdempotencyKey.
	Write          bool
	SafeToRetry    bool
	IdempotencyKey string
}

// Meta is the part of the response envelope used here.
type Meta struct {
	TraceID    string   `json:"traceId"`
	Message    string   `json:"message"`
	Code       string   `json:"code"`
	Details    []any    `json:"details"`
	Warnings   []string `json:"warnings"`
	Page       int      `json:"page"`
	Pages      int      `json:"pages"`
	Total      int64    `json:"total"`
	NextCursor string   `json:"nextCursor"`
}

// Response is a 2xx answer.
type Response struct {
	Status int
	Raw    []byte
	Meta   Meta
}

// Error is a non-2xx answer.
type Error struct {
	Status       int
	Code         string
	Message      string
	TraceID      string
	Details      []any
	Method, Path string
	// Unsure: a write may have taken effect although it reported failure.
	Unsure bool
}

func (e *Error) Error() string {
	msg := e.Message
	if msg == "" {
		msg = http.StatusText(e.Status)
	}
	for _, d := range e.Details {
		if m, ok := d.(map[string]any); ok {
			field, _ := m["field"].(string)
			text, _ := m["message"].(string)
			if field != "" || text != "" {
				msg += "\n  " + strings.TrimSpace(field+" "+text)
			}
		}
	}
	out := fmt.Sprintf("%s (%d", msg, e.Status)
	if e.Code != "" {
		out += " " + e.Code
	}
	if e.TraceID != "" {
		out += ", request " + e.TraceID
	}
	return out + ")"
}

// NetworkError is a request that got no answer.
type NetworkError struct {
	Err    error
	Unsure bool
}

func (e *NetworkError) Error() string { return "could not reach the DataDack API: " + e.Err.Error() }
func (e *NetworkError) Unwrap() error { return e.Err }

// NewIdempotencyKey returns a random key.
func NewIdempotencyKey() string { return "cli-" + rand.Text() }

// Do sends a request with the client's token, retrying where that is safe.
func (c *Client) Do(ctx context.Context, r Request) (*Response, error) {
	// Only where the API honours it: Go's HTTP client itself repeats a request
	// that carries this header when the connection drops.
	if r.Write && r.SafeToRetry && r.IdempotencyKey == "" {
		r.IdempotencyKey = NewIdempotencyKey()
	}
	canRetry := !r.Write || r.SafeToRetry
	refreshed, uncertain := false, false
	for attempt := 1; ; attempt++ {
		token, err := c.Token(ctx, false)
		if err != nil {
			return nil, err
		}
		resp, header, err := c.send(ctx, r, token)

		var ae *Error
		if errors.As(err, &ae) && ae.Status == http.StatusUnauthorized && !refreshed {
			// Refused before anything ran, so repeating it is safe for a
			// write too. A key that was revoked fails the exchange itself.
			refreshed = true
			if _, err := c.Token(ctx, true); err != nil {
				return nil, err
			}
			attempt--
			continue
		}
		if err == nil {
			return resp, nil
		}

		var ne *NetworkError
		if !errors.As(err, &ne) && ae == nil {
			return nil, err // not an answer from the API: nothing to retry
		}
		retryable := false
		switch {
		case ctx.Err() != nil:
			if ne != nil {
				ne.Unsure = r.Write
			}
			return nil, err
		case ne != nil:
			retryable = true
			uncertain = uncertain || r.Write
		case ae.Status == http.StatusTooManyRequests:
			retryable = true
		case ae.Code == codeInFlight:
			// The first attempt is still running on the server. Asking again
			// with the same key gets its answer once it is done.
			retryable = true
			uncertain = true
		case ae.Status == http.StatusBadGateway, ae.Status == http.StatusServiceUnavailable, ae.Status == http.StatusGatewayTimeout:
			retryable = true
			uncertain = uncertain || r.Write
		case ae.Status >= 500:
			// A plain 500 on a write came from the handler, which may have
			// stopped half way. Do not run it again unasked.
			retryable = !r.Write
			uncertain = uncertain || r.Write
		}
		if !retryable || !canRetry || attempt >= maxAttempts {
			if ne != nil {
				ne.Unsure = uncertain
			} else if ae != nil {
				// After an unanswered attempt even a 4xx does not say what the
				// first attempt did ("already in flight", "name taken").
				ae.Unsure = uncertain
			}
			return nil, err
		}
		wait := backoff(attempt)
		if ra := retryAfter(header); ra > 0 {
			wait = ra
		}
		if wait > maxRetryAfter {
			return nil, err
		}
		if c.Note != nil && wait >= 3*time.Second {
			c.Note(fmt.Sprintf("the API asked to slow down; retrying in %ds", int(wait.Seconds())))
		}
		if serr := c.Sleep(ctx, wait); serr != nil {
			return nil, serr
		}
	}
}

// Post sends an unauthenticated JSON POST and returns the envelope's data, or
// the whole answer of an OAuth endpoint, which has no envelope. It is the
// sign-in exchange (auth.PostFunc).
func (c *Client) Post(ctx context.Context, path string, body any) (json.RawMessage, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	resp, _, err := c.send(ctx, Request{Method: http.MethodPost, Path: path, Body: raw}, "")
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(path, "/oauth/") {
		return resp.Raw, nil
	}
	var env struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(resp.Raw, &env); err != nil {
		return nil, errors.New("the sign-in answer was not JSON")
	}
	return env.Data, nil
}

func (c *Client) send(ctx context.Context, r Request, token string) (*Response, http.Header, error) {
	var body io.Reader
	if r.Body != nil {
		body = bytes.NewReader(r.Body)
	}
	req, err := http.NewRequestWithContext(ctx, r.Method, c.Endpoint+r.Path, body)
	if err != nil {
		return nil, nil, err
	}
	for k, v := range r.Headers {
		req.Header.Set(k, v)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("User-Agent", c.UserAgent)
	req.Header.Set("Accept", "application/json")
	if r.Account != "" {
		req.Header.Set("X-Account-Id", r.Account)
	}
	if r.IdempotencyKey != "" {
		req.Header.Set("Idempotency-Key", r.IdempotencyKey)
	}
	if r.Body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	start := time.Now()
	resp, err := c.http.Do(req)
	if err != nil {
		// url.Error repeats the full URL, whose query may hold an input.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		c.debug(r, 0, "", start)
		return nil, nil, &NetworkError{Err: err}
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	c.debug(r, resp.StatusCode, resp.Header.Get("X-Request-Id"), start)
	if err != nil {
		return nil, resp.Header, &NetworkError{Err: err}
	}
	if len(raw) > maxResponse {
		return nil, resp.Header, errors.New("the answer is larger than 64 MB; narrow the request")
	}
	var env struct {
		Meta    Meta   `json:"meta"`
		Message string `json:"message"`
		OAuth   string `json:"error_description"` // RFC 6749 §5.2
		// OAuth's error code. Elsewhere "error" may be anything.
		Error any `json:"error"`
	}
	_ = json.Unmarshal(raw, &env)
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return &Response{Status: resp.StatusCode, Raw: raw, Meta: env.Meta}, resp.Header, nil
	}
	e := &Error{Status: resp.StatusCode, Code: env.Meta.Code, Message: env.Meta.Message,
		TraceID: env.Meta.TraceID, Details: env.Meta.Details, Method: r.Method, Path: r.Path}
	if code, ok := env.Error.(string); ok && e.Code == "" && strings.HasPrefix(r.Path, "/oauth/") {
		e.Code = code
	}
	if e.Message == "" {
		e.Message = cmp.Or(env.Message, env.OAuth)
	}
	if e.TraceID == "" {
		e.TraceID = resp.Header.Get("X-Request-Id")
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		e.Message = "the endpoint answered with a redirect, which is not followed; check the endpoint"
	}
	return nil, resp.Header, e
}

func (c *Client) debug(r Request, status int, trace string, start time.Time) {
	if c.Debug == nil {
		return
	}
	p, _, hasQuery := strings.Cut(r.Path, "?")
	if hasQuery {
		p += "?…"
	}
	c.Debug(fmt.Sprintf("%s %s -> %d in %dms request=%s", r.Method, p, status, time.Since(start).Milliseconds(), trace))
}

func retryAfter(h http.Header) time.Duration {
	v := strings.TrimSpace(h.Get("Retry-After"))
	if v == "" {
		return 0
	}
	if s, err := strconv.Atoi(v); err == nil && s >= 0 {
		return time.Duration(s) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		return max(time.Until(t), 0)
	}
	return 0
}

// backoff is 0.5s, 1s, 2s … plus up to half again, so clients spread out.
func backoff(attempt int) time.Duration {
	base := 500 * time.Millisecond << (attempt - 1)
	j, err := rand.Int(rand.Reader, big.NewInt(int64(base/2)))
	if err != nil {
		return base
	}
	return base + time.Duration(j.Int64())
}
