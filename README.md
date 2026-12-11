# Orca

Orca is a small container runtime written in Go.
It pulls images from Docker Hub, or any registry that allows anonymous pulls.
Then it runs them as containers, using namespaces, OverlayFS, cgroups v2 and a bridge.
There's no daemon: no dockerd, no containerd, just one binary you run with sudo.

## Motivation

I built Orca to learn the technology behind Docker.
Containers felt like magic, and I wanted to see the actual pieces.
Writing a runtime turned out to be a great excuse to learn how Linux works under the hood.
I also picked up a lot of general OS knowledge along the way.

It's a learning project, not a production tool.
Please don't run untrusted images with it.

## Building from source

### Prerequisites

- Linux with kernel 5.14 or newer, since Orca relies on `cgroup.kill`.
- cgroups v2 at `/sys/fs/cgroup`, with the `cpu`, `memory` and `pids` controllers.
- OverlayFS support in the kernel.
- `ip` (from iproute2), `iptables`, `sysctl` and `nsenter` on the host.
- Go 1.25.4 or newer.
- Root to run Orca. Building it doesn't need root.

Any recent systemd-based distro covers the kernel and cgroup parts out of the box.
If you want to run `make lint`, you'll also need golangci-lint v2.

### Build

```bash
git clone https://github.com/ahmed0427/orca.git
cd orca
make build
```

That leaves an `orca` binary in the repo root.
`make build` just runs `go build -o orca ./cmd/orca`, so you can run that directly too.

### Tests

```bash
make test   # unit tests, no root needed
make lint   # golangci-lint, including the e2e tests
make e2e    # builds orca, pulls real images, runs real containers
```

`make e2e` runs the test binary with `sudo`, so expect a password prompt.
It needs network access, because it pulls `busybox:musl` and `haproxy:3.2-alpine`.

## Usage

Every command needs root, so all the examples below use `sudo`.
Without it you'll get permission errors on `/var/orca`, mounts or cgroups.

Running `orca` with no arguments, or `orca help`, prints the command list:

```text
$ ./orca
Usage: orca <command> [args...]

Commands:
  run        Run a command in a new container
  exec       Run a command in a running container
  pull       Pull an image from a registry
  rm         Remove an image tag or container
  stop       Stop a running container
  logs       Print a detached container's output
  verify     Verify structural integrity of an image
  images     List downloaded image tags
  containers List containers
  prune      Remove unused image layers and blobs

Run 'orca <command> --help' for more information on a command.
```

Every command also accepts `--help`.

### Image names

Image names work the way they do in Docker:

| You type                 | Orca uses                          |
|--------------------------|------------------------------------|
| `alpine`                 | `docker.io/library/alpine:latest`  |
| `busybox:musl`           | `docker.io/library/busybox:musl`   |
| `grafana/grafana`        | `docker.io/grafana/grafana:latest` |
| `ghcr.io/owner/app:1.0`  | `ghcr.io/owner/app:1.0`            |
| `alpine@sha256:<digest>` | that exact manifest, with no tag   |

If the first part has a dot or a colon, or is `localhost`, it's the registry.
Otherwise the image comes from Docker Hub.
Single-name Docker Hub images get the `library/` prefix, like `library/alpine`.

Only anonymous pulls work, so private images are out for now.
For multi-arch images, Orca picks the variant that matches your OS and CPU.

### `pull`: download an image

```text
orca pull IMAGE
```

This downloads the image's manifest, config and layers.
The layers get extracted into `/var/orca/layers`.
Layers you already have are skipped, so a second image on the same base pulls fast.

```text
$ sudo ./orca pull busybox:musl
Pulling from docker.io/library/busybox:musl
7c1d7bc5a2f3 [====================] 100% (816.6 KB/816.6 KB)
Digest: sha256:c9ad541b61c139f331017a452efb032bfd31631602df83de77a73edcb59b0a41
Status: Downloaded newer image for docker.io/library/busybox:musl
Extracting layers... Done
```

The progress bars redraw in place while the layers download.

### `images`: list downloaded images

```text
orca images
```

This lists every image you've pulled, sorted by name, with the size of its layers.

```text
$ sudo ./orca images
IMAGE                               DISK USAGE
docker.io/library/alpine:latest     8.3 MB
docker.io/library/busybox:musl      1.4 MB
```

Images share layers, so the sizes can add up to more than what's really on disk.

### `run`: start a container

```text
orca run [OPTIONS] IMAGE [COMMAND...]
```

This creates a new container from an image and runs it.
`run` doesn't pull for you, so pull the image first.

| Option              | What it does                                         |
|---------------------|------------------------------------------------------|
| `-d`                | Run in the background and print the container ID     |
| `-p HOST:CONTAINER` | Forward a TCP port from the host to the container    |
| `-e KEY=VALUE`      | Set an environment variable; repeat for more         |
| `-memory LIMIT`     | Memory limit, like `256m` or `1g`                    |
| `-cpu N`            | CPU limit in cores, like `0.5` or `1.5` (min `0.01`) |
| `-pids N`           | Maximum number of processes in the container         |

Go's flag parser accepts `--memory` as well as `-memory`, so use whichever you like.
Options must come before the image name.
Everything after the image name is the command to run.

#### The command

The command follows Docker's rules.
If you give a command, it replaces the image's default `Cmd`.
If the image has an `Entrypoint`, it runs in front of your command or the `Cmd`.
With no command and no default in the image, `run` fails.

Orca also applies the image's environment, working directory and user.
It adds a default `PATH` if the image doesn't set one.
It also sets `HOSTNAME`, `TERM` and `HOME`.
`-e` adds variables and overrides the image's, plus `PATH`, `TERM` and `HOME`.

#### Foreground

Without `-d`, the container runs attached to your terminal.
Its output goes straight to your screen.
When it exits, `orca run` exits with the same code.

```text
$ sudo ./orca run alpine echo "hello from a container"
hello from a container

$ sudo ./orca run alpine sh -c 'exit 3'; echo "exit code: $?"
exit code: 3
```

Ctrl-C, SIGTERM, SIGQUIT and SIGHUP are forwarded to the container.
If the container dies from a signal, the exit code is 128 plus the signal number.

Stdin is connected, but Orca doesn't allocate a terminal.
Interactive shells still work, they just have no prompt and no job control:

```text
$ sudo ./orca run alpine sh
head -1 /etc/os-release
NAME="Alpine Linux"
exit
```

#### Background

With `-d`, `run` waits for the container to start, prints its ID and returns:

```text
$ sudo ./orca run -d busybox:musl sleep 1000
673a1b2cd4e1
```

A detached container's stdout and stderr go to a file in its state directory.
`orca logs` prints that file; see [`logs`](#logs-show-a-containers-output).

#### Ports

`-p 8080:80` forwards TCP port 8080 on the host to port 80 in the container.
It works both from other machines and from the host's own `localhost`.
You get one `-p` per container, and it's TCP only.

```text
$ sudo ./orca run -d -p 8080:8000 busybox:musl httpd -f -p 8000 -h /etc
673a1c4e9b07
$ curl http://localhost:8080/resolv.conf
nameserver 1.1.1.1
```

#### Resource limits

```bash
sudo ./orca run -memory 64m -cpu 0.5 -pids 20 alpine echo limited
```

Each container gets its own cgroup at `/sys/fs/cgroup/orca/<id>`.
Any limit you leave out means that resource is unlimited.

#### What the container gets

- Its own PID, mount, UTS, IPC and network namespaces.
- The container ID as its hostname.
- A copy-on-write root filesystem, so changes never touch the image.
- A fresh `/proc` and a minimal `/dev` with `null`, `zero`, `urandom` and friends.
- An address on the `orca0` bridge, in `10.200.0.0/24`.
- Outbound internet through NAT, with `1.1.1.1` as its DNS server.
- Docker's default set of capabilities, and nothing more.
- `no_new_privs`, so setuid programs can't hand root back.

### `exec`: run a command in a running container

```text
orca exec CONTAINER_ID COMMAND...
```

This runs a command inside a container that is already running.
It uses `nsenter` to join the container's namespaces and root filesystem.
Its input and output are connected to your terminal.
`orca exec` exits with the command's exit code.

```text
$ sudo ./orca exec 673a1b2cd4e1 /bin/echo hi
hi
```

It gets the container's environment and cgroup, so the limits apply.
It is still less isolated than the container itself: it runs as root, with
all capabilities.

### `containers`: list containers

```text
orca containers
```

This shows every container Orca knows about, running or exited:

```text
$ sudo ./orca containers
CONTAINER ID    IMAGE                               COMMAND         STATUS       CREATED
673a1b2cd4e1    docker.io/library/busybox:musl      sleep 1000      Up           2m4s ago
673a19f0b2aa    docker.io/library/alpine:latest     sh -c exit 3    Exited (3)   9m1s ago
```

Commands longer than 12 characters get cut short.
Exited containers stick around until you remove them, just like in Docker.
If a container died and nobody recorded its exit code, it shows
`Exited (unknown)`.

### `rm`: remove a container or an image

```text
orca rm IMAGE|CONTAINER_ID|all
```

`rm` looks at the argument to decide what you mean:

- An existing container's ID removes that container.
  If the container is still running, it gets killed.
  Then its cgroup, mount, network namespace, port rule and state directory go away.
- `all` removes every container.
  It also tears down the `orca0` bridge and Orca's iptables rules.
- Anything else is an image name.
  The tag is removed, and any layers no other image uses are deleted right away.

```text
$ sudo ./orca rm 673a1b2cd4e1
container with ID 673a1b2cd4e1 is removed

$ sudo ./orca rm all
all containers are removed

$ sudo ./orca rm busybox:musl
Untagged: docker.io/library/busybox:musl
Deleted: d0407800f885
image busybox:musl is removed
```

`rm` kills a running container right away.
Use `stop` first if it should get a chance to shut down cleanly.

Orca doesn't check whether containers still use an image you remove.
Remove the containers first.

### `stop`: stop a container

```text
orca stop CONTAINER_ID
```

This sends SIGTERM to the container's first process and waits up to 10
seconds for the container to exit.
If it's still running after that, every process in it gets SIGKILL.
The container stays listed, as `Exited`, until you `rm` it.

The first process is PID 1 inside the container, and PID 1 ignores SIGTERM
unless it sets a handler.
So a plain `sleep 1000` always waits the full 10 seconds, like in Docker.

```text
$ sudo ./orca stop 673a1b2cd4e1
container with ID 673a1b2cd4e1 is stopped
```

### `logs`: show a container's output

```text
orca logs CONTAINER_ID
```

This prints everything a detached container has written so far, stdout and
stderr mixed, in the order they were written.
The output lives in `/var/orca/containers/<id>/output.log` and is deleted
with the container.

```text
$ sudo ./orca logs 673a1b2cd4e1
hello from the background
```

Foreground containers write straight to your terminal, so they have no logs.

### `verify`: check an image on disk

```text
orca verify IMAGE
```

This re-hashes the stored manifest and config, and checks that every layer exists.

```text
$ sudo ./orca verify alpine
Image is fine
```

If something is broken, it tells you what and how to fix it, then exits with 1:

```text
Critical: image corrupted: config hash mismatch
Run './orca rm alpine' to remove it, then re-download.
```

### `prune`: clean up unused data

```text
orca prune
```

This deletes blobs and layers that no image uses anymore.
It also cleans up leftovers from interrupted pulls.
It prints nothing when it succeeds.
`rm IMAGE` already prunes, so you mostly need this after a pull got killed halfway.

### Where things live

- `/var/orca` holds images, layers and container state.
- `/sys/fs/cgroup/orca` holds a cgroup for every container that has started.
- The `orca0` bridge and the `ORCA-*` iptables chains belong to Orca.

`sudo ./orca rm all` cleans up the containers, the bridge and the iptables rules.
Pulled images stay until you `rm` them.

### A typical session

```bash
sudo ./orca pull busybox:musl
sudo ./orca run busybox:musl uname -a
id=$(sudo ./orca run -d -p 8080:8000 busybox:musl httpd -f -p 8000 -h /etc)
curl http://localhost:8080/resolv.conf
sudo ./orca containers
sudo ./orca rm "$id"
sudo ./orca rm busybox:musl
```

## Documentation

This README only covers using Orca.
For how it works on the inside, have a look at these:

- [docs/architecture.md](docs/architecture.md): packages, types, disk layout, `run` flow.
- [docs/concepts.md](docs/concepts.md): the Linux features Orca is built on.

Each section in `concepts.md` points to the code that uses that feature.
