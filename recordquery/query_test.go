package recordquery

import "testing"

func TestExact(t *testing.T) {
	l := Lookup{"plan", "title", "秋  季", []string{"title", "amount"}}
	q, e := l.SQL()
	if e != nil {
		t.Fatal(e)
	}
	v, e := Parse(q)
	if e != nil || v.Value != l.Value {
		t.Fatal(v, e)
	}
	for _, bad := range []string{"", "'", "line\nbreak", "north--x", "a\\b", "a;", "trailing "} {
		l.Value = bad
		if _, e := l.SQL(); e == nil {
			t.Fatal(bad)
		}
	}
	for _, bad := range []string{q + ";", q + " OR true", "SELECT title FROM plan LIMIT 2"} {
		if _, e := Parse(bad); e == nil {
			t.Fatal(bad)
		}
	}
}
