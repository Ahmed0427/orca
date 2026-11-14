# Linux concepts orca is built on

A container is not a kernel object. It's an ordinary process that the kernel has been told to show a smaller, separate view of the system. Each section below is one piece of that view.

## Namespaces: what a process can see

A namespace gives a process its own private copy of one kind of system resource. Orca creates a container's first process with five of them:

| Namespace | The container gets its own… |
|---|---|
| mount (`CLONE_NEWNS`) | list of mounts, so mounting `/proc` inside doesn't touch the host's |
| UTS (`CLONE_NEWUTS`) | hostname |
| PID (`CLONE_NEWPID`) | process numbers: the first process is PID 1 inside, but has a normal PID on the host |
| IPC (`CLONE_NEWIPC`) | shared memory and message queues |
| network (via `ip netns`) | network interfaces, IPs, routes |

Children inherit their parent's namespaces, so everything the container starts stays inside.

**Where in orca:** `newIsolatedCmd` in `internal/container/start.go` sets the clone flags; `Init` in `init.go` runs inside them.

## Mount propagation: private mounts

A new mount namespace starts as a copy of the host's mounts, and a copy can stay *linked* to the original. On most hosts (systemd) `/` is **shared**: a mount made on either side appears on the other. **Slave** means mounts flow from the host into the copy only. **Private** means no link at all. `/proc/self/mountinfo` shows the link as `shared:N` or `master:N`.

Orca makes every mount private (`MS_REC|MS_PRIVATE` on `/`) before it mounts anything, so the container's `/proc` and `/dev` never show up on the host, and the host's later mounts never show up inside.

**Where in orca:** the first `unix.Mount` in `Init` (`init.go`).

## The re-exec trick: how orca gets inside

Go can't run setup code between "create the process" and "run the user's command". So orca starts **itself** again (`/proc/self/exe _init_ <id>`) in the new namespaces. `main` sees `_init_` and calls `container.Init`, which sets the hostname, changes root, mounts `/proc`, and finally `exec`s the user's command. `exec` replaces the program but keeps the PID, so the whole chain is one process.

**Where in orca:** `newIsolatedCmd` (start), `cmd/orca/main.go` (the `_init_` case), `Init` in `init.go`.

## pivot_root, and why chroot isn't enough

`chroot(dir)` only changes where a process's paths start. The host's `/` is still mounted in the namespace, just out of sight. Root inside can climb back out: make a folder, `chroot` into it **without** `cd`-ing in, so the current folder is now *outside* the root, then `cd ..` as many times as needed and `chroot .` there. That's the classic escape.

`pivot_root(new, old)` instead swaps which mount is the namespace's `/` and moves the old root to `old`. Orca uses `pivot_root(".", ".")`: the old root ends up stacked on top of the new one, and `umount(".", MNT_DETACH)` removes it. After that the host's `/` isn't in the namespace at all, so there's nothing to climb back to. It needs private mounts (previous section) and a new root that is a mount point, which the overlay is.

**Where in orca:** `pivotRoot` in `init.go`.

## Capabilities: root split into pieces

The kernel doesn't check "is this root?" but "does this process have the capability for this?". There are ~41 of them: `CAP_SYS_ADMIN` (mount and much more), `CAP_SYS_MODULE` (load kernel code), `CAP_SYS_TIME`, `CAP_NET_ADMIN`… A root process normally has all of them.

Each process has several capability sets. The **bounding set** is the ceiling: no later `exec` can get a capability outside it, and it can only shrink. Orca drops everything from it except Docker's 14 defaults (chown, kill, bind ports below 1024, …). When root then `exec`s the command, it gets exactly those. `/proc/self/status` shows them as hex bit masks (`CapEff`, `CapBnd`); `capsh --decode=<hex>` prints the names.

A non-root user gets no capabilities at all: `setuid` to a non-zero uid clears them.

One hole is left: a setuid-root program (`su`, `passwd`) gives whoever runs it root again. **no_new_privs** closes it: once set, `exec` never adds privileges (setuid bits and file capabilities are ignored). It's inherited by every child and can't be turned off.

**Where in orca:** `dropCapabilities` in `caps.go`, called in `Init` before `switchUser`; `PR_SET_NO_NEW_PRIVS` just before the final `exec`.

## OverlayFS: a filesystem made of layers

An image is a stack of read-only layer folders. OverlayFS shows them merged as one folder (`root/`). Writes go to a separate folder (`upper/`), so many containers share the same layers without changing them. Deleting a file from a lower layer is recorded in `upper/` as a "whiteout": a character device with number 0/0.

**Where in orca:** `mountOverlay` in `start.go`; `Image.LayerDirs` gives the order (top layer first); `unpack.go` turns image whiteouts (`.wh.name` files) into overlay whiteouts.

## Device nodes and /dev

A device node is a special file that stands for a driver, not data. Its type (`c` for character) and two numbers (major, minor) pick the driver: `1,3` is `/dev/null`, `1,9` is `/dev/urandom`. `mknod` creates one anywhere; whoever can open it talks to that driver.

So a container must not see the host's `/dev`: `/dev/sda` there is the whole disk. Orca mounts an empty tmpfs (a filesystem in RAM) on the container's `/dev` and creates only harmless nodes: `null`, `zero`, `full`, `random`, `urandom`, `tty`, plus `fd`, `stdin`, `stdout`, `stderr` links into `/proc/self/fd`.

Two more filesystems go inside it. `devpts` on `/dev/pts` makes terminals (ptys) for programs like `ssh` or `script`; `newinstance` keeps them apart from the host's. A tmpfs on `/dev/shm` is where programs share memory.

**Where in orca:** `mountDev` in `init.go`.

## Users: the kernel only knows numbers

A process runs as a uid and gid (numbers). Names like `haproxy` exist only in `/etc/passwd` and `/etc/group`, so inside a container they come from the image's files, not the host's. Files store owner numbers too, which is why extracting a layer must keep them. A process switches with `setgroups`, `setgid`, then `setuid`, in that order: once it gives up root, it can't change its groups any more.

**Where in orca:** `resolveUser` in `user.go`, `switchUser` in `init.go`, owners kept in `unpack.go`.

## cgroups v2: what a process can use

A cgroup is a folder under `/sys/fs/cgroup`. The processes listed in its `cgroup.procs` share the limits written in its files (`memory.max`, `cpu.max`, `pids.max`). A child process starts in its parent's cgroup, so a container can't escape its limits. Two files make cleanup easy: writing `1` to `cgroup.kill` kills every process inside, and `cgroup.events` says `populated 0` once it's empty.

**Where in orca:** `cgroup.go`. `Container.start` creates the cgroup first and asks the kernel to create the process inside it (`CLONE_INTO_CGROUP`); `cgroup.destroy` kills and waits using inotify.

## veth, bridge and NAT: how a container reaches the network

- A **veth pair** is a virtual cable with two ends. Orca puts one end in the container's network namespace (renamed `eth0`) and leaves the other on the host.
- The **bridge** `orca0` is a virtual switch on the host. Every container's host-side veth is plugged into it, and its address (`10.200.0.1`) is the containers' gateway.
- **NAT (masquerade)** rewrites outgoing packets from `10.200.0.x` to the host's address, so replies come back. **DNAT** forwards a host port to a container port (`-p 8080:80`).

**Where in orca:** `network.go`: `Bridge.ensure` (switch + iptables rules), `Bridge.attach` (netns, veth, IP, port mapping), `endpoint.detach`.
