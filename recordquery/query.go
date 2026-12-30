// Package recordquery defines the portable, single-record SELECT used by both
// generated applications and development adapters. It does not execute SQL.
package recordquery

import (
	"errors"
	"regexp"
	"strings"
)

type Lookup struct {
	Table, Key, Value string
	Columns           []string
}

var name = regexp.MustCompile("^[a-z][a-z0-9_]{0,62}$")

// No escapes, quotes, wildcards, control characters or vendor-specific syntax.
var literal = regexp.MustCompile("^[\\p{L}\\p{N}][\\p{L}\\p{N} ._@-]{0,159}$")
var syntax = regexp.MustCompile("^SELECT ([a-z0-9_,]+) FROM ([a-z0-9_]+) WHERE ([a-z0-9_]+) = '([^']+)' LIMIT 2$")
var invalid = errors.New("record lookup requires a unique text key and explicit portable columns")

// SQL always fetches up to two rows: a second match is an ambiguity, not success.
func (l Lookup) SQL() (string, error) {
	if !name.MatchString(l.Table) || !name.MatchString(l.Key) || !literal.MatchString(l.Value) || strings.Contains(l.Value, "--") || strings.TrimSpace(l.Value) != l.Value || len(l.Columns) > 32 {
		return "", invalid
	}
	seen := map[string]bool{}
	for _, k := range l.Columns {
		if !name.MatchString(k) || seen[k] {
			return "", invalid
		}
		seen[k] = true
	}
	if !seen[l.Key] {
		return "", invalid
	}
	return "SELECT " + strings.Join(l.Columns, ",") + " FROM " + l.Table + " WHERE " + l.Key + " = '" + l.Value + "' LIMIT 2", nil
}
func Parse(s string) (Lookup, error) {
	m := syntax.FindStringSubmatch(s)
	if m == nil {
		return Lookup{}, invalid
	}
	l := Lookup{m[2], m[3], m[4], strings.Split(m[1], ",")}
	if q, e := l.SQL(); e != nil || q != s {
		return Lookup{}, invalid
	}
	return l, nil
}
