package container

import "testing"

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
