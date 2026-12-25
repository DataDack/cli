package catalog

import (
	"encoding/json"
	"regexp"
	"strings"
)

// A resource has a UUID, and a number that is counted per type over all
// accounts. People see and type the number, as in the console: VM-17. The API
// takes only the UUID.

var serialID = regexp.MustCompile(`^([A-Za-z]+)-([1-9][0-9]{0,9})$`)

// SplitSerial reads an id such as VM-17. The source lists the resources it may
// name; it is nil when s is not such an id.
func SplitSerial(s string) (src *SuggestionSource, number json.Number) {
	m := serialID.FindStringSubmatch(s)
	if m == nil {
		return nil, ""
	}
	return load().serials[strings.ToUpper(m[1])], json.Number(m[2])
}

// SerialOf is a row's id for people, or "" when the row has no number.
func SerialOf(row map[string]any, prefix string) string {
	n, _ := row["tenant_serial"].(json.Number)
	if prefix == "" || n == "" || n == "0" {
		return ""
	}
	return prefix + "-" + n.String()
}

// Serial is the prefix of the resources a command answers with: the list, the
// create, and everything at /{id}. Anything deeper may answer with something else.
func (t *Tool) Serial() string {
	if t.Request == nil {
		return ""
	}
	path, _, _ := strings.Cut(t.Request.URL, "?")
	for _, src := range load().sources {
		if src.Serial == "" {
			continue
		}
		list, _, _ := strings.Cut(src.Tool.Request.URL, "?")
		if path == list {
			return src.Serial
		}
		if rest, ok := strings.CutPrefix(path, list+"/"); ok && placeholderSeg.MatchString(rest) {
			return src.Serial
		}
	}
	return ""
}
