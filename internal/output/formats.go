package output

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// writeText prints values separated by tabs, a row per line and no heading,
// for cut and awk. Amounts are as the API sent them.
func writeText(w io.Writer, v any, o Options) error {
	line := func(m map[string]any, cols []string) string {
		cells := make([]string, len(cols))
		for i, c := range cols {
			if cells[i] = Clean(plain(m[c])); cells[i] == "" {
				cells[i] = none
			}
		}
		return strings.Join(cells, "\t")
	}
	var lines []string
	m, isMap := v.(map[string]any)
	items, isList := v.([]any)
	if isMap {
		if inner, ok := Items(m); ok {
			items, isList = inner, true
		}
	}
	rows, objects := maps(items)
	switch {
	case v == nil:
		return nil
	case isList && objects:
		cols := columns(rows, o.Columns)
		for _, r := range rows {
			lines = append(lines, line(r, cols))
		}
	case isList:
		for _, x := range items {
			lines = append(lines, Clean(plain(x)))
		}
	case isMap && len(o.Columns) > 0:
		lines = []string{line(m, o.Columns)}
	case isMap:
		for _, k := range order(m) {
			lines = append(lines, k+"\t"+line(m, []string{k}))
		}
	default:
		lines = []string{Clean(plain(v))}
	}
	if len(lines) == 0 {
		return nil
	}
	_, err := fmt.Fprintln(w, strings.Join(lines, "\n"))
	return err
}

func writeYAML(w io.Writer, v any) error {
	enc := yaml.NewEncoder(w)
	enc.SetIndent(2)
	n, err := yamlNode(v)
	if err != nil {
		return err
	}
	if err := enc.Encode(n); err != nil {
		return err
	}
	return enc.Close()
}

// yamlNode keeps numbers exactly as the API sent them.
func yamlNode(v any) (*yaml.Node, error) {
	switch t := v.(type) {
	case json.Number:
		tag := "!!int"
		if strings.ContainsAny(t.String(), ".eE") {
			tag = "!!float"
		}
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: t.String()}, nil
	case map[string]any:
		n := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			key, err := yamlNode(k)
			if err != nil {
				return nil, err
			}
			val, err := yamlNode(t[k])
			if err != nil {
				return nil, err
			}
			n.Content = append(n.Content, key, val)
		}
		return n, nil
	case []any:
		n := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		for _, x := range t {
			val, err := yamlNode(x)
			if err != nil {
				return nil, err
			}
			n.Content = append(n.Content, val)
		}
		return n, nil
	}
	n := &yaml.Node{}
	return n, n.Encode(v)
}
