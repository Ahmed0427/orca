package container

import "path/filepath"

const Root = "/var/orca/containers"

func Path(id string) string { return filepath.Join(Root, id) }
