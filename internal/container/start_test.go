package container

import (
	"slices"
	"testing"
)

func TestArgv(t *testing.T) {
	tests := []struct {
		name                          string
		entrypoint, imageCmd, userCmd []string
		want                          []string
	}{
		{"image cmd only", nil, []string{"sh"}, nil, []string{"sh"}},
		{"user cmd replaces image cmd", nil, []string{"sh"}, []string{"ls"}, []string{"ls"}},
		{"entrypoint gets image cmd as args", []string{"redis"}, []string{"--port", "1"}, nil, []string{"redis", "--port", "1"}},
		{"user cmd replaces cmd, not entrypoint", []string{"redis"}, []string{"--port", "1"}, []string{"-v"}, []string{"redis", "-v"}},
		{"entrypoint alone", []string{"top"}, nil, nil, []string{"top"}},
		{"nothing", nil, nil, nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := argv(tt.entrypoint, tt.imageCmd, tt.userCmd); !slices.Equal(got, tt.want) {
				t.Errorf("argv(%q, %q, %q) = %q, want %q", tt.entrypoint, tt.imageCmd, tt.userCmd, got, tt.want)
			}
		})
	}
}
