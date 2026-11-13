package container

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// resolveUser turns an image's User ("name", "uid", "name:group",
// "uid:gid"…) into numbers, using the contents of the container's
// /etc/passwd and /etc/group. Without a group, a listed user gets its
// primary group from passwd, and an unlisted uid gets group 0, like Docker.
func resolveUser(spec, passwd, group string) (uid, gid int, err error) {
	if spec == "" {
		return 0, 0, nil
	}
	userPart, groupPart, hasGroup := strings.Cut(spec, ":")
	uid, fields, err := lookupID(userPart, passwd)
	if err != nil {
		return 0, 0, fmt.Errorf("user %q: %w", userPart, err)
	}
	if hasGroup {
		gid, _, err = lookupID(groupPart, group)
		if err != nil {
			return 0, 0, fmt.Errorf("group %q: %w", groupPart, err)
		}
	} else if fields != nil {
		if gid, err = strconv.Atoi(fields[3]); err != nil {
			return 0, 0, fmt.Errorf("bad passwd line for %q: %w", userPart, err)
		}
	}
	return uid, gid, nil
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
