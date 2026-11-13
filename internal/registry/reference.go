package registry

import (
	"fmt"
	"regexp"
	"strings"
)

const (
	defaultRegistry  = "docker.io"
	defaultNamespace = "library"
	defaultTag       = "latest"
)

type Reference struct {
	Registry   string
	Repository string
	Tag        string
	Digest     string
}

var (
	componentRe = regexp.MustCompile(`^[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*$`)
	tagRe       = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
	digestRe    = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
)

func ParseReference(s string) (Reference, error) {
	invalid := fmt.Errorf("invalid image reference %q", s)

	var r Reference
	if i := strings.Index(s, "@"); i != -1 {
		r.Digest = s[i+1:]
		s = s[:i]
		if !digestRe.MatchString(r.Digest) {
			return Reference{}, invalid
		}
	}
	if i := strings.LastIndex(s, ":"); i != -1 && !strings.Contains(s[i:], "/") {
		r.Tag = s[i+1:]
		s = s[:i]
		if !tagRe.MatchString(r.Tag) {
			return Reference{}, invalid
		}
	}
	if r.Tag == "" && r.Digest == "" {
		r.Tag = defaultTag
	}

	parts := strings.Split(s, "/")
	if len(parts) > 1 && (strings.ContainsAny(parts[0], ".:") || parts[0] == "localhost") {
		r.Registry = parts[0]
		parts = parts[1:]
	} else {
		r.Registry = defaultRegistry
	}

	if len(parts) == 1 && r.Registry == defaultRegistry {
		parts = append([]string{defaultNamespace}, parts...)
	}
	for _, p := range parts {
		if !componentRe.MatchString(p) {
			return Reference{}, invalid
		}
	}
	r.Repository = strings.Join(parts, "/")
	return r, nil
}

func (r Reference) String() string {
	s := r.Registry + "/" + r.Repository
	if r.Tag != "" {
		s += ":" + r.Tag
	}
	if r.Digest != "" {
		s += "@" + r.Digest
	}
	return s
}
