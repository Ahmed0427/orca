package container

import "testing"

func TestSplitPorts(t *testing.T) {
	if host, ctr, ok := splitPorts("8080:80"); !ok || host != "8080" || ctr != "80" {
		t.Errorf(`splitPorts("8080:80") = %q, %q, %v`, host, ctr, ok)
	}
	for _, bad := range []string{"", "8080", ":80", "8080:", "1:2:3"} {
		if _, _, ok := splitPorts(bad); ok {
			t.Errorf("splitPorts(%q) ok, want rejected", bad)
		}
	}
}
