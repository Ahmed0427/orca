package container

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

func Init(id string) error {
	unix.CloseOnExec(3)

	c, err := Load(id)
	if err != nil {
		return err
	}

	if err := syscall.Sethostname([]byte(c.ID)); err != nil {
		return fmt.Errorf("failed to set hostname: %w", err)
	}

	// cut every mount link to the host, so no mount below leaks out or in
	if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		return fmt.Errorf("failed to make mounts private: %w", err)
	}

	if err := pivotRoot(c.rootfs()); err != nil {
		return fmt.Errorf("failed to change root: %w", err)
	}

	if err := os.MkdirAll("/proc", 0755); err != nil {
		return fmt.Errorf("failed to create /proc inside container: %w", err)
	}

	if err := syscall.Mount("proc", "/proc", "proc", 0, ""); err != nil {
		return fmt.Errorf("failed to mount procfs: %w", err)
	}

	if err := mountDev(); err != nil {
		return err
	}

	resolvConf := "/etc/resolv.conf"
	if err := os.WriteFile(resolvConf, []byte("nameserver 1.1.1.1"), 0644); err != nil {
		return fmt.Errorf("failed to write container resolv.conf: %w", err)
	}

	// Docker creates a WorkingDir the image doesn't have
	if err := os.MkdirAll(c.WorkingDir, 0755); err != nil {
		return fmt.Errorf("failed to create working directory: %w", err)
	}
	if err := os.Chdir(c.WorkingDir); err != nil {
		return fmt.Errorf("failed to enter working directory: %w", err)
	}

	if len(c.Cmd) == 0 {
		return errors.New("no command given and the image has no default command")
	}
	// before switchUser: dropping needs CAP_SETPCAP, which a non-root user lacks
	if err := dropCapabilities(); err != nil {
		return err
	}
	u, err := switchUser(c.User)
	if err != nil {
		return err
	}
	env := slices.Clone(c.Env)
	if !slices.ContainsFunc(c.Env, func(s string) bool {
		return strings.HasPrefix(s, "HOSTNAME=")
	}) {
		env = append(env, "HOSTNAME="+c.ID)
	}
	if !hasEnv(env, "HOME") {
		env = append(env, "HOME="+u.home)
	}
	for _, kv := range c.Env {
		if p, ok := strings.CutPrefix(kv, "PATH="); ok {
			// LookPath searches orca's own PATH, which is still the host's
			if err := os.Setenv("PATH", p); err != nil {
				return err
			}
		}
	}
	path, err := exec.LookPath(c.Cmd[0])
	if err != nil {
		return fmt.Errorf("command %q not found in the container: %w", c.Cmd[0], err)
	}
	// from here on, exec can't add privileges: setuid programs like su and
	// file capabilities are ignored. It's inherited and can't be undone.
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("failed to set no_new_privs: %w", err)
	}
	return syscall.Exec(path, c.Cmd, env)
}

// switchUser drops root for the image's user. Init calls it last,
// because mounting and writing files above need root.
func switchUser(spec string) (user, error) {
	passwd, err := readIfExists("/etc/passwd")
	if err != nil {
		return user{}, err
	}
	group, err := readIfExists("/etc/group")
	if err != nil {
		return user{}, err
	}
	u, err := resolveUser(spec, passwd, group)
	if err != nil {
		return user{}, err
	}
	// replaces the supplementary groups orca inherited from the host
	if err := syscall.Setgroups(u.groups); err != nil {
		return user{}, fmt.Errorf("failed to set groups: %w", err)
	}
	if err := syscall.Setgid(u.gid); err != nil {
		return user{}, fmt.Errorf("failed to set group: %w", err)
	}
	if err := syscall.Setuid(u.uid); err != nil {
		return user{}, fmt.Errorf("failed to set user: %w", err)
	}
	return u, nil
}

// readIfExists returns "" for a missing file: images without /etc/passwd
// can still use numeric users.
func readIfExists(path string) (string, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	return string(b), err
}

// pivotRoot makes newRoot the container's /. Unlike chroot, which only
// changes where paths start, it takes the host's root out of the mount
// namespace, so there's nothing left to climb back to.
func pivotRoot(newRoot string) error {
	if err := unix.Chdir(newRoot); err != nil {
		return err
	}
	// pivot_root(".", ".") stacks the old root on top of the new one at /,
	// and unmounting "." then removes the old root (man 2 pivot_root)
	if err := unix.PivotRoot(".", "."); err != nil {
		return fmt.Errorf("pivot_root failed: %w", err)
	}
	if err := unix.Unmount(".", unix.MNT_DETACH); err != nil {
		return fmt.Errorf("failed to unmount the old root: %w", err)
	}
	return unix.Chdir("/")
}

// mountDev gives the container its own /dev with only harmless devices.
// The image's /dev is usually empty, so without this /dev/null is missing
// and "> /dev/null" creates a plain file.
func mountDev() error {
	if err := os.MkdirAll("/dev", 0755); err != nil {
		return err
	}
	if err := unix.Mount("tmpfs", "/dev", "tmpfs", unix.MS_NOSUID, "mode=755,size=64m"); err != nil {
		return fmt.Errorf("failed to mount /dev: %w", err)
	}
	devices := []struct {
		name         string
		major, minor uint32
	}{
		{"null", 1, 3}, {"zero", 1, 5}, {"full", 1, 7},
		{"random", 1, 8}, {"urandom", 1, 9}, {"tty", 5, 0},
	}
	for _, d := range devices {
		path := "/dev/" + d.name
		if err := unix.Mknod(path, unix.S_IFCHR, int(unix.Mkdev(d.major, d.minor))); err != nil {
			return fmt.Errorf("failed to create %s: %w", path, err)
		}
		if err := os.Chmod(path, 0666); err != nil {
			return err
		}
	}
	mounts := []struct {
		path, fstype, data string
		flags              uintptr
	}{
		// newinstance: the container's terminals are separate from the host's
		{"/dev/pts", "devpts", "newinstance,ptmxmode=0666,mode=0620,gid=5", unix.MS_NOSUID | unix.MS_NOEXEC},
		{"/dev/shm", "tmpfs", "mode=1777,size=64m", unix.MS_NOSUID | unix.MS_NODEV | unix.MS_NOEXEC},
	}
	for _, m := range mounts {
		if err := os.Mkdir(m.path, 0755); err != nil {
			return err
		}
		if err := unix.Mount(m.fstype, m.path, m.fstype, m.flags, m.data); err != nil {
			return fmt.Errorf("failed to mount %s: %w", m.path, err)
		}
	}
	links := map[string]string{
		"fd": "/proc/self/fd", "stdin": "/proc/self/fd/0",
		"stdout": "/proc/self/fd/1", "stderr": "/proc/self/fd/2",
		"ptmx": "pts/ptmx",
	}
	for name, target := range links {
		if err := os.Symlink(target, "/dev/"+name); err != nil {
			return err
		}
	}
	return nil
}
