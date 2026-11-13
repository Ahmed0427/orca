package registry

import (
	"fmt"
	"strings"
)

const (
	DefaultRegistry  = "docker.io"
	DefaultNamespace = "library"
	DefaultTag       = "latest"
)

type Reference struct {
	Registry   string
	Repository string
	Tag        string
	Digest     string
}

func ParseReference(s string) (Reference, error) {
	var r Reference
	if i := strings.Index(s, "@"); i != -1 {
		r.Digest = s[i+1:]
		s = s[:i]
	}
	if i := strings.LastIndex(s, ":"); i != -1 && !strings.Contains(s[i:], "/") {
		r.Tag = s[i+1:]
		s = s[:i]
	}
	if r.Tag == "" && r.Digest == "" {
		r.Tag = DefaultTag
	}

	parts := strings.Split(s, "/")
	if len(parts) > 1 && (strings.ContainsAny(parts[0], ".:") || parts[0] == "localhost") {
		r.Registry = parts[0]
		parts = parts[1:]
	} else {
		r.Registry = DefaultRegistry
	}

	if len(parts) == 1 && r.Registry == DefaultRegistry {
		parts = append([]string{DefaultNamespace}, parts...)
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

func ParseImageTarget(targetImage string) (registry, namespace, repo, tag string) {
	tag = DefaultTag
	colonIndex := strings.LastIndex(targetImage, ":")
	if colonIndex != -1 && !strings.Contains(targetImage[colonIndex:], "/") {
		tag = targetImage[colonIndex+1:]
		targetImage = targetImage[:colonIndex]
	}

	parts := strings.Split(targetImage, "/")

	if len(parts) > 1 && (strings.Contains(parts[0], ".") ||
		strings.Contains(parts[0], ":") || parts[0] == "localhost") {
		registry = parts[0]
		parts = parts[1:]
	} else {
		registry = DefaultRegistry
	}

	if len(parts) == 1 {
		namespace = DefaultNamespace
		repo = parts[0]
	} else {
		namespace = strings.Join(parts[0:len(parts)-1], "/")
		repo = parts[len(parts)-1]
	}

	return registry, namespace, repo, tag
}

func FullRef(registry, namespace, repo, tag string) string {
	return fmt.Sprintf("%s/%s/%s:%s", registry, namespace, repo, tag)
}
