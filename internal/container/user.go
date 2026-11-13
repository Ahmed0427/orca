package container

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// user is who the container's process runs as.
type user struct {
	uid, gid int
	groups   []int // other groups that list the user in /etc/group
	home     string
}

// resolveUser turns an image's User ("name", "uid", "name:group",
// "uid:gid"…) into numbers, using the contents of the container's
// /etc/passwd and /etc/group. Without a group, a listed user gets its
// primary group from passwd, and an unlisted uid gets group 0, like Docker.
// No User means root.
func resolveUser(spec, passwd, group string) (user, error) {
	u := user{home: "/"}
	userPart, groupPart, hasGroup := strings.Cut(cmp.Or(spec, "0"), ":")
	uid, fields, err := lookupID(userPart, passwd)
	if err != nil {
		return u, fmt.Errorf("user %q: %w", userPart, err)
	}
	u.uid = uid
	if hasGroup {
		if u.gid, _, err = lookupID(groupPart, group); err != nil {
			return u, fmt.Errorf("group %q: %w", groupPart, err)
		}
	} else if fields != nil {
		if u.gid, err = strconv.Atoi(fields[3]); err != nil {
			return u, fmt.Errorf("bad passwd line for %q: %w", userPart, err)
		}
	}
	if fields != nil {
		if u.groups, err = memberOf(fields[0], group); err != nil {
			return u, err
		}
		if len(fields) > 5 {
			u.home = fields[5]
		}
	}
	return u, nil
}

// memberOf returns the gids of the groups whose member list (the 4th
// field of an /etc/group line, comma-separated) has name in it.
func memberOf(name, group string) ([]int, error) {
	var gids []int
	for line := range strings.SplitSeq(group, "\n") {
		fields := strings.Split(line, ":")
		if len(fields) < 4 || !slices.Contains(strings.Split(fields[3], ","), name) {
			continue
		}
		gid, err := strconv.Atoi(fields[2])
		if err != nil {
			return nil, fmt.Errorf("bad group line %q: %w", line, err)
		}
		gids = append(gids, gid)
	}
	return gids, nil
}

// lookupID finds a name or number in a passwd or group file, both
// "name:password:id:...", and returns the id and the line's fields.
// A number that isn't listed is returned as is, with no fields.
func lookupID(nameOrID, file string) (int, []string, error) {
	for line := range strings.SplitSeq(file, "\n") {
		fields := strings.Split(line, ":")
		if len(fields) >= 4 && (fields[0] == nameOrID || fields[2] == nameOrID) {
			id, err := strconv.Atoi(fields[2])
			return id, fields, err
		}
	}
	id, err := strconv.Atoi(nameOrID)
	if err != nil {
		return 0, nil, errors.New("not found")
	}
	return id, nil, nil
}
