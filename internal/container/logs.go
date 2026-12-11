package container

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

func Logs(id string, out io.Writer) error {
	c, err := Load(id)
	if err != nil {
		return err
	}
	fd, err := os.Open(filepath.Join(stateDir(c.ID), "output.log"))
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("this container ran in the foreground; its output wasn't saved")
	}
	if err != nil {
		return err
	}
	defer fd.Close()
	_, err = io.Copy(out, fd)
	return err
}
