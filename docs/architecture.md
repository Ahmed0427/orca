# Architecture

Orca is one Go binary with three internal packages. Each answers one question:

| Package | Question | Main types |
|---|---|---|
| `internal/registry` | Where does an image come from? | `Reference`, `Client`, `Manifest`, `Config` |
| `internal/image` | How is it stored on disk? | `Store`, `Image` |
| `internal/container` | How does it run? | `Container`, `cgroup`, `Bridge`, `endpoint` |

Lowercase names (`cgroup`, `endpoint`, `attach`…) are private to their package: only `container` itself uses them.

Imports only go one way: `cmd/orca → container → image → registry`. `cmd/orca` also uses `registry` to parse image names.

## Types

```mermaid
classDiagram
    direction LR

    class Reference {
        Registry
        Repository
        Tag
        Digest
        ParseReference(s) Reference
        String() string
    }
    class Client {
        NewClient(ref) Client
        Manifest(tagOrDigest)
        Config(digest, size)
        Blob(digest, size, w)
    }
    class Store {
        OpenStore(root) Store
        Pull(ref)
        Get(ref) Image
        List()
        Verify(ref)
        Remove(ref)
        Prune()
    }
    class Image {
        Ref
        Manifest
        Config
        LayerDirs() []string
        Size() int64
    }
    class Container {
        ID, Image, Cmd, Env
        Ports, IP, Limits
        Pid, ExitCode, CreatedAt
        Create(img, cmd, opts) Container
        Load(id) Container
        Start(detach)
        Status() string
    }
    class cgroup {
        path
        newCgroup(id, limits)
        destroy()
    }
    class Bridge {
        Name, IP, Subnet
        ensure()
        attach(id, ports) endpoint
        Teardown()
    }
    class endpoint {
        ContainerID, IP, Ports
        detach()
    }

    Client ..> Reference : built from
    Store ..> Client : Pull uses
    Store --> Image : Get returns
    Container ..> Image : created from
    Container --> cgroup : runs inside
    Container --> endpoint : plugged in via
    Bridge --> endpoint : attach returns
```

## On disk

```
/var/orca/
├── blobs/sha256:<hash>      manifests, configs (and layer archives while pulling)
├── layers/<id>/             extracted layers, shared by all containers
├── tags.json                image name → manifest digest
├── tags.lock                flock so concurrent pulls don't lose tags
└── containers/<id>/
    ├── state.json           the saved Container
    ├── upper/ work/ root/   overlayfs: container's changes, scratch, merged view
    └── output.log           output of detached containers
```

## `orca run alpine echo hi`

```mermaid
sequenceDiagram
    participant CLI as orca run
    participant S as image.Store
    participant C as Container
    participant K as Linux kernel
    participant I as orca _init_

    CLI->>S: Get("docker.io/library/alpine:latest")
    S-->>CLI: Image (manifest, config, layer dirs)
    CLI->>C: Create(img, ["echo","hi"], opts)
    C->>K: mount overlay (layers + upper)
    C->>K: Bridge.attach: netns, veth pair, IP, iptables
    C->>C: save state.json
    CLI->>C: Start(detach=false)
    C->>K: create cgroup, write limits
    C->>K: clone into cgroup + new namespaces:<br/>ip netns exec … orca _init_ <id>
    K->>I: same process, now inside the container
    I->>K: private mounts, sethostname, pivot_root, mount /proc and /dev
    I->>K: exec("echo hi") — replaces orca, same PID
    K-->>C: process exits (Wait returns)
    C->>K: endpoint.detach (remove netns, veth, rules)
    C->>C: save ExitCode
    C-->>CLI: exit with the container's exit code
```

Detached (`-d`) is the same, except a background `orca _shim_ <id>` process does the `Start`/`Wait` part, and `orca run -d` returns once the shim says the container is running.
