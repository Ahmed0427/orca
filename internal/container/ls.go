package container

import "os"

func IDs() ([]string, error) {
	entries, err := os.ReadDir(stateRoot)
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
