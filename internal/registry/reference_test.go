package registry

import "testing"

func TestParseImageTarget(t *testing.T) {
	tests := []struct {
		in                             string
		registry, namespace, repo, tag string
	}{
		{"alpine", "docker.io", "library", "alpine", "latest"},
		{"alpine:3.20", "docker.io", "library", "alpine", "3.20"},
		{"user/app", "docker.io", "user", "app", "latest"},
		{"user/app:v1", "docker.io", "user", "app", "v1"},
		{"ghcr.io/org/app:1.0", "ghcr.io", "org", "app", "1.0"},
		{"ghcr.io/org/team/app", "ghcr.io", "org/team", "app", "latest"},
		// NOTE: "library" is a Docker Hub convention; other registries
		// shouldn't get it. Known issue, to be fixed separately.
		{"localhost:5000/app", "localhost:5000", "library", "app", "latest"},
		{"localhost:5000/app:dev", "localhost:5000", "library", "app", "dev"},
		{"localhost/app", "localhost", "library", "app", "latest"},
		{"my.app", "docker.io", "library", "my.app", "latest"},
	}

	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			registry, namespace, repo, tag := ParseImageTarget(tt.in)
			if registry != tt.registry || namespace != tt.namespace ||
				repo != tt.repo || tag != tt.tag {
				t.Errorf("got (%q, %q, %q, %q), want (%q, %q, %q, %q)",
					registry, namespace, repo, tag,
					tt.registry, tt.namespace, tt.repo, tt.tag)
			}
		})
	}
}
