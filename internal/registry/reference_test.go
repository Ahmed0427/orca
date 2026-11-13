package registry

import (
	"strings"
	"testing"
)

var digest = strings.Repeat("a", 64)

func TestParseReference(t *testing.T) {
	tests := []struct {
		in   string
		want Reference
	}{
		{"alpine", Reference{"docker.io", "library/alpine", "latest", ""}},
		{"alpine:3.20", Reference{"docker.io", "library/alpine", "3.20", ""}},
		{"user/app", Reference{"docker.io", "user/app", "latest", ""}},
		{"user/app:v1", Reference{"docker.io", "user/app", "v1", ""}},
		{"ghcr.io/org/app:1.0", Reference{"ghcr.io", "org/app", "1.0", ""}},
		{"ghcr.io/org/team/app", Reference{"ghcr.io", "org/team/app", "latest", ""}},
		{"localhost:5000/app", Reference{"localhost:5000", "app", "latest", ""}},
		{"localhost:5000/app:dev", Reference{"localhost:5000", "app", "dev", ""}},
		{"localhost/app", Reference{"localhost", "app", "latest", ""}},
		{"docker.io/alpine", Reference{"docker.io", "library/alpine", "latest", ""}},
		{"my.app", Reference{"docker.io", "library/my.app", "latest", ""}},
		{"alpine@sha256:" + digest, Reference{"docker.io", "library/alpine", "", "sha256:" + digest}},
		{"alpine:3@sha256:" + digest, Reference{"docker.io", "library/alpine", "3", "sha256:" + digest}},
		{"localhost:5000/app@sha256:" + digest, Reference{"localhost:5000", "app", "", "sha256:" + digest}},
	}

	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := ParseReference(tt.in)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestReferenceString(t *testing.T) {
	tests := []struct {
		r    Reference
		want string
	}{
		{Reference{"docker.io", "library/alpine", "3.20", ""}, "docker.io/library/alpine:3.20"},
		{Reference{"docker.io", "library/alpine", "", "sha256:" + digest}, "docker.io/library/alpine@sha256:" + digest},
		{Reference{"docker.io", "library/alpine", "3", "sha256:" + digest}, "docker.io/library/alpine:3@sha256:" + digest},
	}
	for _, tt := range tests {
		if got := tt.r.String(); got != tt.want {
			t.Errorf("String() = %q, want %q", got, tt.want)
		}
	}
}

func TestParseReferenceInvalid(t *testing.T) {
	for _, in := range []string{
		"",
		"Alpine",
		"alpine:",
		"user//app",
		"/alpine",
		"alpine@",
		"alpine@sha256:xyz",
		"alpine:" + strings.Repeat("a", 129),
	} {
		if _, err := ParseReference(in); err == nil {
			t.Errorf("ParseReference(%q) succeeded, want error", in)
		}
	}
}
