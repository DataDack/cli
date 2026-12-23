package output

import (
	"fmt"
	"strconv"
	"strings"
)

// Query selects part of a result: "id", "a.b", "[0].id", "items[].name". A
// bare field applied to a list takes it from every row.
func Query(v any, expr string) (any, error) {
	for expr != "" {
		if strings.HasPrefix(expr, "[") {
			end := strings.IndexByte(expr, ']')
			if end < 0 {
				return nil, fmt.Errorf("--query: missing ] in %q", expr)
			}
			idx := expr[1:end]
			expr = strings.TrimPrefix(expr[end+1:], ".")
			rows, ok := v.([]any)
			if !ok {
				return nil, fmt.Errorf("--query: [%s] needs a list", idx)
			}
			if idx == "" {
				return each(rows, expr)
			}
			i, err := strconv.Atoi(idx)
			if err != nil {
				return nil, fmt.Errorf("--query: %q is not a position", idx)
			}
			if i < 0 {
				i += len(rows)
			}
			if i < 0 || i >= len(rows) {
				return nil, nil
			}
			v = rows[i]
			continue
		}
		end := strings.IndexAny(expr, ".[")
		name := expr
		if end >= 0 {
			name = expr[:end]
		}
		if name == "" {
			return nil, fmt.Errorf("--query: empty field name in %q", expr)
		}
		if rows, ok := v.([]any); ok {
			return each(rows, expr)
		}
		expr = strings.TrimPrefix(expr[len(name):], ".")
		m, ok := v.(map[string]any)
		if !ok {
			return nil, nil
		}
		v = m[name]
	}
	return v, nil
}

func each(rows []any, expr string) (any, error) {
	out := make([]any, 0, len(rows))
	for _, r := range rows {
		x, err := Query(r, expr)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, nil
}
