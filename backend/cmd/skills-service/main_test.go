package main

import "testing"

func TestMemoryLimit(t *testing.T) {
	for _, tc := range []struct {
		name, container, gomemlimit string
		want                        int64
		ok                          bool
	}{
		{"container limit", "268435456", "", 228170137, true},
		{"set by hand", "268435456", "200MiB", 0, false},
		{"unset", "", "", 0, false},
		{"zero", "0", "", 0, false},
		{"not a number", "256Mi", "", 0, false},
	} {
		if got, ok := memoryLimit(tc.container, tc.gomemlimit); got != tc.want || ok != tc.ok {
			t.Errorf("%s: memoryLimit = %d, %v, want %d, %v", tc.name, got, ok, tc.want, tc.ok)
		}
	}
}
