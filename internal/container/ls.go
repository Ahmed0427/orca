package container

import "os"

func ListContainers() ([]string, error) {
	entries, err := os.ReadDir(Root)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	var containers []string
	for _, entry := range entries {
		containers = append(containers, entry.Name())
	}
	return containers, nil
}
