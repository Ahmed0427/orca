package container

import (
	"slices"
	"testing"
)

func TestResolveUser(t *testing.T) {
	const passwd = "root:x:0:0:root:/root:/bin/sh\nhaproxy:x:99:98::/var/lib/haproxy:/sbin/nologin\n"
	const group = "root:x:0:root\nhaproxy:x:98:\nstaff:x:50:\n"
	tests := []struct {
		spec     string
		uid, gid int
		wantErr  bool
	}{
		{"", 0, 0, false},
		{"1000", 1000, 0, false},
		{"1000:1000", 1000, 1000, false},
		{"99", 99, 98, false}, // a listed uid gets its primary group
		{"haproxy", 99, 98, false},
		{"haproxy:staff", 99, 50, false},
		{"haproxy:7", 99, 7, false},
		{"nobody", 0, 0, true},
		{"haproxy:nogroup", 0, 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.spec, func(t *testing.T) {
			u, err := resolveUser(tt.spec, passwd, group)
			if (err != nil) != tt.wantErr {
				t.Fatalf("resolveUser(%q) error = %v, wantErr %v", tt.spec, err, tt.wantErr)
			}
			if !tt.wantErr && (u.uid != tt.uid || u.gid != tt.gid) {
				t.Errorf("resolveUser(%q) = %d:%d, want %d:%d", tt.spec, u.uid, u.gid, tt.uid, tt.gid)
			}
		})
	}
}

func TestResolveUserGroups(t *testing.T) {
	const passwd = "postgres:x:70:70::/var/lib/postgresql:/bin/sh\n"
	const group = "postgres:x:70:\nssl-cert:x:101:postgres,www\naudio:x:29:postgres\nwheel:x:10:root\n"
	tests := []struct {
		spec string
		want []int
	}{
		{"postgres", []int{101, 29}},
		{"70", []int{101, 29}},
		{"1000", nil},
	}
	for _, tt := range tests {
		u, err := resolveUser(tt.spec, passwd, group)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(u.groups, tt.want) {
			t.Errorf("resolveUser(%q).groups = %v, want %v", tt.spec, u.groups, tt.want)
		}
	}
}

func TestResolveUserHome(t *testing.T) {
	const passwd = "root:x:0:0:root:/root:/bin/sh\nhaproxy:x:99:98::/var/lib/haproxy:/sbin/nologin\n"
	for spec, want := range map[string]string{"": "/root", "haproxy": "/var/lib/haproxy", "1000": "/"} {
		u, err := resolveUser(spec, passwd, "")
		if err != nil {
			t.Fatal(err)
		}
		if u.home != want {
			t.Errorf("resolveUser(%q).home = %q, want %q", spec, u.home, want)
		}
	}
}
