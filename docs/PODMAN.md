# Installing Tensorleap with Podman

`leap server install` runs Tensorleap in a single-node k3s cluster that
[k3d](https://k3d.io) creates in containers. Those containers can run on Docker
or on Podman. Both are driven through the Docker API, which Podman serves
natively: the host needs no `docker` command and no `podman-docker` package.

## Which engine is used

The installer picks the engine once, at install, and saves it in the data dir's
`manifests/params.yaml` (`containerRuntime`, `containerHost`). Every later
command (`upgrade`, `reinstall`, `run`, `stop`, `uninstall`, `tools k3d`) uses
the saved engine. It never moves an install to another engine on its own.

For a new install, the order is:

1. `--container-runtime docker|podman`, when given;
2. `$DOCKER_HOST`, when set;
3. Docker, when it answers or is installed;
4. rootful Podman at `/run/podman/podman.sock`.

So a machine with both keeps using Docker unless you pass
`--container-runtime podman`. When Docker is installed but doesn't answer
(stopped, or this user isn't in the `docker` group), the install says so; it
doesn't move to Podman. An install made before Podman support has no
saved engine and stays on Docker.

To move an install to the other engine, uninstall it first: `install
--container-runtime` refuses while a cluster still runs on the saved engine,
or while that engine is installed but doesn't answer.

## Requirements

- Linux (Podman is not supported on macOS; use Docker Desktop there).
- Podman 4 or later, running as root. The installer starts its API socket
  (`podman.socket`), which Podman installs turned off.
- The same CPU, memory and disk as with Docker. The installer measures them
  through Podman.

Not supported yet, pending feasibility tests:

- **Rootless Podman.** The installer refuses a rootless Podman socket.

## GPUs

GPUs work on Podman as on Docker: the installer finds them with `nvidia-smi`,
asks which to use (`--yes` takes all of them), and honors `--gpus`,
`--gpu-devices` and `--cpu`. No setting turns this on.

Podman gives the cluster a GPU through a [CDI](https://github.com/cncf-tags/container-device-interface)
spec, which NVIDIA Container Toolkit writes from the installed driver; Docker
uses the toolkit's runtime instead. When the toolkit or the spec is missing,
outdated (written for another driver version) or names none of the chosen GPUs,
the installer asks, then as root installs the toolkit from NVIDIA's repository
(dnf or apt) and writes `/etc/cdi/nvidia.yaml` with
`nvidia-ctk cdi generate --device-name-strategy=index --device-name-strategy=uuid`,
and checks again. `--yes` answers yes. None of
this needs a restart. On an airgapped host, install the toolkit yourself first.

The installer doesn't install the NVIDIA driver. When the machine has an
NVIDIA GPU (its PCI devices show one) but no `nvidia-smi`, or `nvidia-smi`
fails (a driver installed or updated since the last restart), or there is no
PCI device list to tell, it asks whether to install on the GPU:

- yes stops the install, saying what to do: install the driver and restart, or
  just restart. Run the same command again afterwards: it finds the GPUs and
  installs on them;
- no, and `--yes`, install for CPU. To move to the GPU later, fix the driver
  and run `leap server reinstall`.

Podman can't update a running GPU node (crun can't rewrite its device rules
under cgroup v2), so `--cpu-limit` takes effect there from the node's next
start (`leap server stop`, then `run`), and the install logs that it couldn't
apply the limit.

## What the installer sets up on the host

Docker does these things by itself; on Podman the installer writes them once,
as root (`sudo leap server prepare` does it ahead of time, so later installs
need no sudo; where sudo doesn't search `/usr/local/bin`, as on RHEL, name the
path: `sudo /usr/local/bin/leap server prepare`):

| File | Why |
|---|---|
| `/etc/systemd/system/podman.socket.d/tensorleap.conf` | Lets the `tensorleap` group use Podman's socket (`SocketGroup=tensorleap`, `SocketMode=0660`), as the `docker` group does for Docker. Podman's own tmpfiles rule makes `/run/podman` root-only at every boot, so the drop-in also opens that directory to the group (`0750`) when the socket starts. |
| `/etc/systemd/system/podman.service.d/tensorleap.conf` | Sets `TMPDIR` to the `tmp` folder of Podman's image store (`graphroot` in `storage.conf`, by default `/var/lib/containers/storage/tmp`): Podman's API buffers a whole image archive in `TMPDIR` on load and save, so it goes on the disk sized for images, not a small `/tmp` or root disk. Points the service at the file below with `CONTAINERS_CONF_OVERRIDE`. |
| `/etc/containers/tensorleap-api-service.conf` | Used only by the API service: no process limit on containers (`pids_limit = 0`, see below); container logs (`k8s-file`, 100 MB cap) and events in files, as Docker does, not journald. Podman 4's journald reader can fail with "unable to open a handle to the library", which ends the log stream k3d reads to see the node start. The `podman` command keeps the host's settings. |
| `/etc/systemd/system/tensorleap-podman-restart.service` | Starts the cluster's containers after a reboot: Podman has no daemon to do it. A reboot also starts a cluster that `leap server stop` stopped. It applies the CPU limit again, and creates a missing bind-mount source (a dataset under `/tmp`, say) as Docker does: Podman won't start the container without it. |
| `/etc/containers/registries.conf.d/tensorleap-<registry-port>.conf` | Lets Podman push airgap images to the cluster's registry at `127.0.0.1:<registry-port>` over plain HTTP. One file per port: `tensorleap-5699.conf` for the default port, and another when an airgap install uses another `--registry-port`. Not written when your own `registries.conf` already allows the port. |

The installer adds local users to the `tensorleap` group, as it does for the
data dir (see [MULTI-USER.md](../MULTI-USER.md)).

## CPU limit

`--cpu-limit` works on both engines. Podman 4's Docker-compatible API can't
update a running container, so on Podman the installer uses Podman's own update
endpoint (what `podman update` does). Podman 4 then shows the limit in the
container's cgroup (`cpu.max`) but not in `podman inspect`'s `NanoCpus`.

Podman 4 also forgets an updated limit when the container restarts; Docker
keeps it. So the node container carries its limit in a `tensorleap_cpus` label:
`leap server run` applies it again, and so does the restart unit after a reboot.

## Process limit

Podman limits each container to 2048 processes; Docker sets no limit. A k3s
node running an evaluate's workers needs more. When it hits the limit, its
containerd can't fork and crashes, the node restarts, and the job fails. The
installer removes the limit on the cluster's containers after it creates them
and after `leap server run`. The API service's containers.conf also sets
`pids_limit = 0`, so a node created there starts without a limit and keeps
that through restarts.

## Airgap

The same airgap file works on both engines. The installer loads its images into
Podman, imports the cluster's bootstrap images, and pushes the rest into the
cluster's registry, as on Docker.

Unlike Docker, Podman's API copies a whole image archive to a temporary file
before it loads or sends it. The installer sends it uncompressed, sparing
Podman a second, decompressed copy, so loading the airgap file needs free space
for the uncompressed archive next to Podman's images, on top of the images
themselves: an 18.8 GB file buffered 69 GB (Docker streams the load and needs
none). `leap server pack`
on Podman needs free space for the uncompressed images in the Podman service's
`TMPDIR` (`/tmp` unless `leap server prepare` or an install set it), besides the
output file.

## SELinux

k3d runs its containers privileged, so Podman turns off SELinux separation for
them, and the installer relabels nothing on the host.

## Troubleshooting

| Message | Fix |
|---|---|
| `Podman's socket seems to be not running` | `sudo systemctl enable --now podman.socket` |
| `Podman's socket is not usable by this user` | `sudo leap server prepare`, then sign out and back in. |
| `rootless Podman is not supported yet` | Run Podman as root: `sudo systemctl enable --now podman.socket`. |
| `Tensorleap was installed with Podman, but Docker answers at …` | `$DOCKER_HOST` points at another engine; unset it. |
| `the Docker socket is served by Podman (podman-docker?)` | You passed `--container-runtime docker` but `podman-docker` answers Docker's socket. Install Docker, or use `--container-runtime podman`. |
