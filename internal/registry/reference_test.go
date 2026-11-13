package registry

import "testing"

func TestParseReference(t *testing.T) {
	tests := []struct {
		in   string
		want Reference
	}{
		{"alpine", Reference{"docker.io", "library/alpine", "latest"}},
		{"alpine:3.20", Reference{"docker.io", "library/alpine", "3.20"}},
		{"user/app", Reference{"docker.io", "user/app", "latest"}},
		{"user/app:v1", Reference{"docker.io", "user/app", "v1"}},
		{"ghcr.io/org/app:1.0", Reference{"ghcr.io", "org/app", "1.0"}},
		{"ghcr.io/org/team/app", Reference{"ghcr.io", "org/team/app", "latest"}},
		// NOTE: "library" is a Docker Hub convention; other registries
		// shouldn't get it. Known issue, to be fixed separately.
		{"localhost:5000/app", Reference{"localhost:5000", "library/app", "latest"}},
		{"localhost:5000/app:dev", Reference{"localhost:5000", "library/app", "dev"}},
		{"localhost/app", Reference{"localhost", "library/app", "latest"}},
		{"my.app", Reference{"docker.io", "library/my.app", "latest"}},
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
	r := Reference{"docker.io", "library/alpine", "3.20"}
	if got := r.String(); got != "docker.io/library/alpine:3.20" {
		t.Errorf("String() = %q", got)
	}
}
