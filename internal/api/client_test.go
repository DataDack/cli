package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type fixture struct {
	*Client
	slept []time.Duration
	fresh int
}

func client(url string) *fixture {
	f := &fixture{Client: New(url, "datadack-cli/test")}
	f.Token = func(_ context.Context, fresh bool) (string, error) {
		if fresh {
			f.fresh++
		}
		return fmt.Sprintf("token-%d", f.fresh), nil
	}
	f.Sleep = func(_ context.Context, d time.Duration) error { f.slept = append(f.slept, d); return nil }
	return f
}

// answers replies with each status in turn, then 200, and records requests.
func answers(t *testing.T, header http.Header, statuses ...int) (*httptest.Server, *[]*http.Request) {
	t.Helper()
	var got []*http.Request
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r)
		status := 200
		if len(got) <= len(statuses) {
			status = statuses[len(got)-1]
		}
		for k, v := range header {
			w.Header()[k] = v
		}
		w.WriteHeader(status)
		_, _ = fmt.Fprintf(w, `{"data":{},"meta":{"message":"m%d","code":"C","traceId":"tr"}}`, status)
	}))
	t.Cleanup(s.Close)
	return s, &got
}

func TestReadsRetry(t *testing.T) {
	s, got := answers(t, http.Header{"Retry-After": {"7"}}, 429, 503)
	c := client(s.URL)
	if _, err := c.Do(context.Background(), Request{Method: "GET", Path: "/x"}); err != nil {
		t.Fatal(err)
	}
	if len(*got) != 3 || len(c.slept) != 2 || c.slept[0] != 7*time.Second {
		t.Errorf("%d requests, slept %v", len(*got), c.slept)
	}
	if (*got)[0].Header.Get("Idempotency-Key") != "" {
		t.Error("a read carries no idempotency key")
	}

	s, got = answers(t, nil, 500, 500, 500, 500, 500)
	if _, err := client(s.URL).Do(context.Background(), Request{Method: "GET", Path: "/x"}); err == nil || len(*got) != maxAttempts {
		t.Errorf("%d requests, %v", len(*got), err)
	}
	s, got = answers(t, http.Header{"Retry-After": {"3600"}}, 429)
	if _, err := client(s.URL).Do(context.Background(), Request{Method: "GET", Path: "/x"}); err == nil || len(*got) != 1 {
		t.Errorf("an hour's wait should be the person's decision: %d requests, %v", len(*got), err)
	}
}

func TestWritesRetryOnlyWhereSafe(t *testing.T) {
	for _, status := range []int{429, 500, 502, 503, 504} {
		s, got := answers(t, nil, status)
		_, err := client(s.URL).Do(context.Background(), Request{Method: "POST", Path: "/x", Write: true})
		var ae *Error
		if len(*got) != 1 || !errors.As(err, &ae) {
			t.Fatalf("%d: sent %d times, %v", status, len(*got), err)
		}
		if ae.Unsure != (status != 429) {
			t.Errorf("%d: unsure %v", status, ae.Unsure)
		}
		if (*got)[0].Header.Get("Idempotency-Key") != "" {
			t.Error("a write that is not safe to repeat must not carry a key")
		}
	}
	s, got := answers(t, nil, 503, 429)
	if _, err := client(s.URL).Do(context.Background(), Request{Method: "POST", Path: "/x", Write: true, SafeToRetry: true}); err != nil {
		t.Fatal(err)
	}
	k := (*got)[0].Header.Get("Idempotency-Key")
	if len(*got) != 3 || k == "" || (*got)[2].Header.Get("Idempotency-Key") != k {
		t.Errorf("%d requests; the same key must be used each time", len(*got))
	}
	s, got = answers(t, nil, 500)
	if _, err := client(s.URL).Do(context.Background(), Request{Method: "POST", Path: "/x", Write: true, SafeToRetry: true}); err == nil || len(*got) != 1 {
		t.Errorf("a plain 500 on a write is not repeated: %d", len(*got))
	}
}

func TestExpiredTokenIsRenewedOnce(t *testing.T) {
	s, got := answers(t, nil, 401)
	c := client(s.URL)
	if _, err := c.Do(context.Background(), Request{Method: "POST", Path: "/x", Write: true}); err != nil {
		t.Fatal(err)
	}
	if len(*got) != 2 || (*got)[1].Header.Get("Authorization") != "Bearer token-1" {
		t.Errorf("%d requests", len(*got))
	}
	s, got = answers(t, nil, 401, 401, 401)
	if _, err := client(s.URL).Do(context.Background(), Request{Method: "GET", Path: "/x"}); err == nil || len(*got) != 2 {
		t.Errorf("%d requests, %v", len(*got), err)
	}
}

func TestRedirectsAreNotFollowed(t *testing.T) {
	leaked := 0
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { leaked++ }))
	defer other.Close()
	for _, status := range []int{301, 302, 307, 308} {
		s, _ := answers(t, http.Header{"Location": {other.URL}}, status)
		c := client(s.URL)
		if _, err := c.Do(context.Background(), Request{Method: "GET", Path: "/x"}); err == nil {
			t.Errorf("%d: no error", status)
		}
		s, _ = answers(t, http.Header{"Location": {other.URL}}, status)
		if _, err := client(s.URL).Post(context.Background(), "/api/v1/auth/keys/token", map[string]any{"secret_access_key": "sk"}); err == nil {
			t.Errorf("%d: the key exchange followed a redirect", status)
		}
	}
	if leaked != 0 {
		t.Errorf("%d requests reached the other host", leaked)
	}
}

func TestDebugAndErrorsHoldNoSecrets(t *testing.T) {
	s, _ := answers(t, nil, 400)
	c := client(s.URL)
	var lines []string
	c.Debug = func(l string) { lines = append(lines, l) }
	_, err := c.Do(context.Background(), Request{Method: "POST", Path: "/x?q=private", Body: []byte(`{"password":"hunter22"}`), Write: true})
	all := strings.Join(lines, "\n") + err.Error()
	for _, bad := range []string{"token-0", "hunter22", "private"} {
		if strings.Contains(all, bad) {
			t.Errorf("%q in %s", bad, all)
		}
	}
	if len(lines) != 1 || !strings.Contains(err.Error(), "request tr") {
		t.Errorf("%v %v", lines, err)
	}

	s.Close()
	c.Debug = nil
	_, err = c.Do(context.Background(), Request{Method: "POST", Path: "/x?q=private", Write: true})
	var ne *NetworkError
	if !errors.As(err, &ne) || !ne.Unsure || strings.Contains(err.Error(), "private") {
		t.Errorf("%v", err)
	}
}

// Go's HTTP client repeats a request by itself when it carries a retry key and
// its connection drops. A write that is not safe to repeat must not carry one.
func TestUnsafeWriteIsSentOnceWhenTheConnectionDrops(t *testing.T) {
	var sent atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			sent.Add(1)
			panic(http.ErrAbortHandler)
		}
		_, _ = w.Write([]byte(`{"data":{}}`))
	}))
	defer s.Close()
	c := client(s.URL)
	if _, err := c.Do(context.Background(), Request{Method: "GET", Path: "/x"}); err != nil { // leaves a connection to reuse
		t.Fatal(err)
	}
	_, err := c.Do(context.Background(), Request{Method: "POST", Path: "/x", Write: true})
	var ne *NetworkError
	if !errors.As(err, &ne) || !ne.Unsure || sent.Load() != 1 {
		t.Errorf("sent %d times, %v", sent.Load(), err)
	}
}

// A retry can arrive while the first attempt is still running. That conflict,
// and no other, is waited out with the same key.
func TestInFlightConflictIsWaitedOut(t *testing.T) {
	for code, want := range map[string]int{"IdempotencyKeyInFlight": 3, "IdempotencyOutcomeUnknown": 1, "IdempotencyKeyReuse": 1} {
		var keys []string
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			keys = append(keys, r.Header.Get("Idempotency-Key"))
			if len(keys) < 3 {
				w.WriteHeader(409)
			}
			_, _ = fmt.Fprintf(w, `{"data":{},"meta":{"code":%q}}`, code)
		}))
		_, err := client(s.URL).Do(context.Background(), Request{Method: "POST", Path: "/x", Write: true, SafeToRetry: true})
		s.Close()
		if len(keys) != want || (err == nil) != (want == 3) {
			t.Errorf("%s: %d requests, %v", code, len(keys), err)
		}
		if keys[0] == "" || keys[len(keys)-1] != keys[0] {
			t.Errorf("%s: the key changed: %v", code, keys)
		}
	}
}
