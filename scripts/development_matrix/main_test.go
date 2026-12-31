package main

import "testing"

func TestReleaseInventory(t *testing.T) {
	entries, e := inventory()
	if e != nil {
		t.Fatal(e)
	}
	pairs, ops := map[string]bool{}, map[string]bool{}
	for _, p := range entries {
		if pairs[p.Pair] {
			t.Fatal(p.Pair)
		}
		pairs[p.Pair] = true
		for _, op := range p.Operations {
			k := p.Pair + "/" + op.Key
			if ops[k] || op.Path == "" || op.ContractSHA256 == "" {
				t.Fatal(k)
			}
			ops[k] = true
		}
	}
	if len(pairs) != 103 || len(ops) != 425 {
		t.Fatal(len(pairs), len(ops))
	}
}
