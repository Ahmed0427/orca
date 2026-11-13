package container

import "testing"

func TestCPUMax(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"1", "100000 100000"},
		{"1.5", "150000 100000"},
		{"0.5", "50000 100000"},
		{"4", "400000 100000"},
	}
	for _, tt := range tests {
		got, err := cpuMax(tt.in)
		if err != nil || got != tt.want {
			t.Errorf("cpuMax(%q) = %q, %v; want %q", tt.in, got, err, tt.want)
		}
	}
	for _, bad := range []string{"abc", "0", "-1", "0.001"} {
		if _, err := cpuMax(bad); err == nil {
			t.Errorf("cpuMax(%q) succeeded, want error", bad)
		}
	}
}
