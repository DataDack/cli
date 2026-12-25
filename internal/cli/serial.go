package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/DataDack/ddack-cli/internal/catalog"
)

// readable gives a result the ids the console shows: VM-17 where the UUID was,
// and the UUID beside it. Only for tables; the other formats are the API's.
func (a *App) readable(v any, prefix string) any {
	if prefix == "" || a.flags.output != "table" || a.flags.query != "" {
		return v
	}
	switch t := v.(type) {
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = a.readable(x, prefix)
		}
		return out
	case map[string]any:
		id := catalog.SerialOf(t, prefix)
		out := make(map[string]any, len(t)+1)
		for k, x := range t {
			if _, isList := x.([]any); isList && id == "" && (k == "items" || k == "rows") {
				x = a.readable(x, prefix)
			}
			out[k] = x
		}
		if id != "" {
			out["id"], out["uuid"] = id, t["id"]
			if len(a.flags.columns) == 0 { // they say the same again
				delete(out, "tenant_serial")
				delete(out, "typed_id")
			}
		}
		return out
	}
	return v
}

// serialPrefix is the prefix for what a command answered.
func serialPrefix(t *catalog.Tool, args map[string]any, out any) string {
	if p := t.Serial(); p != "" {
		return p
	}
	// An action such as /instances/{id}/power may answer with the resource it
	// acted on, or with something else: the id tells.
	m, _ := out.(map[string]any)
	id := text(m, "id")
	if id == "" {
		return ""
	}
	for in, v := range args {
		if v == id {
			if src, _ := t.Suggest(in); src != nil {
				return src.Serial
			}
		}
	}
	return ""
}

func idInput(name string) bool {
	return name != "account_id" && (name == "id" || strings.HasSuffix(name, "_id") || strings.HasSuffix(name, "_ids"))
}

// lookup turns ids such as VM-17 into UUIDs. Each list is read once.
type lookup struct {
	a     *App
	ctx   context.Context
	lists map[*catalog.SuggestionSource][]map[string]any
}

func (a *App) lookup(ctx context.Context) *lookup {
	return &lookup{a: a, ctx: ctx, lists: map[*catalog.SuggestionSource][]map[string]any{}}
}

// inputs returns the inputs with every number replaced, also inside objects.
func (l *lookup) inputs(t *catalog.Tool, args map[string]any) (map[string]any, error) {
	out := make(map[string]any, len(args))
	for in, v := range args {
		want := ""
		if src, _ := t.Suggest(in); src != nil {
			want = src.Serial
		}
		x, err := l.value(in, "--"+t.Flag(in), want, v)
		if err != nil {
			return nil, err
		}
		out[in] = x
	}
	return out, nil
}

func (l *lookup) value(name, flag, want string, v any) (any, error) {
	switch t := v.(type) {
	case string:
		if idInput(name) {
			return l.uuid(flag, want, t)
		}
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			var err error
			if out[i], err = l.value(name, flag, want, x); err != nil {
				return nil, err
			}
		}
		return out, nil
	case map[string]any:
		if name == "tags" { // the person's own text
			return v, nil
		}
		out := make(map[string]any, len(t))
		for k, x := range t {
			var err error
			if out[k], err = l.value(k, flag+" "+k, "", x); err != nil {
				return nil, err
			}
		}
		return out, nil
	}
	return v, nil
}

// uuid finds the resource a number names. want is the prefix the input takes,
// when that is known. Anything that is not such an id is returned as it is.
func (l *lookup) uuid(flag, want, id string) (string, error) {
	src, number := catalog.SplitSerial(id)
	if src == nil {
		return id, nil
	}
	if want != "" && want != src.Serial {
		return "", usage(fmt.Errorf("%s takes an id such as %s-%s, not %s", flag, want, number, id))
	}
	rows, read := l.lists[src]
	if !read {
		var err error
		if rows, err = l.a.sourceRows(l.ctx, src, map[string]any{}, true); err != nil {
			code := ExitError
			var x *Exit
			if errors.As(err, &x) {
				code = x.Code
			}
			return "", fail(code, fmt.Errorf("%s could not be looked up; its UUID works without that\n%w", id, err))
		}
		l.lists[src] = rows
	}
	found := ""
	for _, r := range rows {
		if strings.EqualFold(catalog.SerialOf(r, src.Serial), id) {
			if found != "" {
				return "", fail(ExitConflict, fmt.Errorf("%s names more than one resource; use the UUID", id))
			}
			found = field(r, src.ID)
		}
	}
	if found == "" {
		return "", fail(ExitNotFound, fmt.Errorf("there is no %s in this account\nA deleted one is found only by its UUID.\n\nTo see what there is:\n  %s", strings.ToUpper(id), named("{cmd} "+src.Tool.Group+" "+src.Tool.Command())))
	}
	return found, nil
}
