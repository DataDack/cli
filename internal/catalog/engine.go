package catalog

// The request engine. It is a port of cloud_platform's
// apps/mcpserver/tools/engine.go and must keep the same rules, so one
// catalogue entry makes the same request from the MCP server and from here:
// a value that is exactly one placeholder sends the input with its type and is
// left out when the input is not given; a placeholder inside longer text is
// filled in as text.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// Spec is a tool's request template.
type Spec struct {
	Method  string         `json:"method"`
	URL     string         `json:"url"`
	Headers map[string]any `json:"headers,omitempty"`
	Query   map[string]any `json:"query,omitempty"`
	Body    any            `json:"body,omitempty"`
	Pick    string         `json:"pick,omitempty"`
}

// Request is one platform API request, ready to send.
type Request struct {
	Method  string
	Path    string // absolute path with query
	Headers map[string]string
	Body    []byte
	Pick    string
}

var (
	wholePlaceholder = regexp.MustCompile(`^\{([A-Za-z0-9_]+)\}$`)
	anyPlaceholder   = regexp.MustCompile(`\{([A-Za-z0-9_]+)\}`)
)

type absent struct{}

func isAbsent(v any) bool { _, ok := v.(absent); return ok }

// Build fills a request template from its arguments.
func Build(spec *Spec, args map[string]any) (*Request, error) {
	var missing []string
	var badSegment string
	path := anyPlaceholder.ReplaceAllStringFunc(spec.URL, func(s string) string {
		name := s[1 : len(s)-1]
		val := lookup(args, name)
		if isAbsent(val) || text(val) == "" {
			missing = append(missing, name)
			return ""
		}
		t := text(val)
		// PathEscape leaves "." and ".." alone, and a proxy may normalise
		// them into a different route from the one that was confirmed.
		if t == "." || t == ".." {
			badSegment = name
		}
		return url.PathEscape(t)
	})
	if len(missing) > 0 {
		return nil, fmt.Errorf("missing required input: %s", strings.Join(missing, ", "))
	}
	if badSegment != "" {
		return nil, fmt.Errorf("%s is not a valid identifier", badSegment)
	}
	if !strings.HasPrefix(path, "/") {
		return nil, fmt.Errorf("request path %q is not absolute", spec.URL)
	}
	u, err := url.Parse(path)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	for k, v := range spec.Query {
		val := fill(v, args)
		if isAbsent(val) {
			continue
		}
		if list, ok := val.([]any); ok {
			for _, item := range list {
				q.Add(k, text(item))
			}
			continue
		}
		q.Set(k, text(val))
	}
	u.RawQuery = q.Encode()

	r := &Request{Method: spec.Method, Path: u.RequestURI(), Headers: map[string]string{}, Pick: spec.Pick}
	for k, v := range spec.Headers {
		if val := fill(v, args); !isAbsent(val) {
			r.Headers[k] = text(val)
		}
	}
	if spec.Body != nil {
		if body := fill(spec.Body, args); !isAbsent(body) {
			if r.Body, err = json.Marshal(body); err != nil {
				return nil, err
			}
		}
	}
	return r, nil
}

// Decode reads a response body and applies the request's pick. An empty body
// answers with the status; a body that is not JSON comes back as text.
func Decode(status int, raw []byte, pickExpr string) any {
	if len(bytes.TrimSpace(raw)) == 0 {
		return map[string]any{"status": status}
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var decoded any
	if err := dec.Decode(&decoded); err != nil {
		return string(raw)
	}
	if picked := pick(decoded, pickExpr); picked != nil {
		return picked
	}
	return decoded
}

func norm(name string) string {
	return strings.ToLower(strings.ReplaceAll(name, "_", ""))
}

func lookup(args map[string]any, name string) any {
	if v, ok := args[name]; ok && v != nil {
		return v
	}
	for k, v := range args {
		if norm(k) == norm(name) && v != nil {
			return v
		}
	}
	return absent{}
}

func fill(v any, args map[string]any) any {
	switch t := v.(type) {
	case string:
		if m := wholePlaceholder.FindStringSubmatch(t); m != nil {
			return lookup(args, m[1])
		}
		return anyPlaceholder.ReplaceAllStringFunc(t, func(s string) string {
			val := lookup(args, s[1:len(s)-1])
			if isAbsent(val) {
				return ""
			}
			return text(val)
		})
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			if f := fill(val, args); !isAbsent(f) {
				out[k] = f
			}
		}
		return out
	case []any:
		out := make([]any, 0, len(t))
		for _, val := range t {
			if f := fill(val, args); !isAbsent(f) {
				out = append(out, f)
			}
		}
		return out
	default:
		return v
	}
}

func text(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case json.Number:
		return t.String()
	case bool:
		return strconv.FormatBool(t)
	case int:
		return strconv.Itoa(t)
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	default:
		b, _ := json.Marshal(t)
		return string(b)
	}
}

// pick applies the response selector: "data", "a.b", or a projection
// "data.{out: field, other: nested.field}".
func pick(v any, expr string) any {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return v
	}
	path, proj := expr, ""
	if i := strings.Index(expr, ".{"); i >= 0 && strings.HasSuffix(expr, "}") {
		path, proj = expr[:i], expr[i+2:len(expr)-1]
	} else if strings.HasPrefix(expr, "{") && strings.HasSuffix(expr, "}") {
		path, proj = "", expr[1:len(expr)-1]
	}
	v = walk(v, path)
	if proj == "" || v == nil {
		return v
	}
	project := func(obj any) any {
		out := map[string]any{}
		for _, entry := range strings.Split(proj, ",") {
			name, src, ok := strings.Cut(entry, ":")
			if !ok {
				name, src = entry, entry
			}
			out[strings.TrimSpace(name)] = walk(obj, strings.TrimSpace(src))
		}
		return out
	}
	if list, ok := v.([]any); ok {
		out := make([]any, len(list))
		for i, item := range list {
			out[i] = project(item)
		}
		return out
	}
	return project(v)
}

func walk(v any, path string) any {
	if path == "" {
		return v
	}
	for _, seg := range strings.Split(path, ".") {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[seg]
	}
	return v
}
