# Podman Support: PR Review Guide

Use this guide to review every PR that adds Podman support to the Tensorleap
installer, in `helm-charts` and in `leap-cli`. It holds the background, the
rules every PR must keep, the full list of changes with what "done" means for
each, and the test evidence a PR needs before merge.

**How to use it**

1. Read the PR description. Note the change IDs it claims to cover (section 3).
2. Run the general checklist (section 4) and the checklist for each area it
   touches (section 5).
3. Check the test evidence against section 6.
4. Block on any red flag in section 7.
5. After merge, mark the covered IDs as done in section 3, and update section 9
   when an open question gets answered.

To review with Claude: "Review PR #N against `docs/PODMAN-PR-REVIEW-GUIDE.md`".

Code locations below are as of `master` at `dfffc20a`. Line numbers drift, so
follow the function names.

---

## 1. Background

- **Problem.** Some customers can't install Docker. `leap server install`
  creates the cluster with k3d. k3d runs k3s inside containers that it creates
  through the Docker API, so today the installer needs Docker.
- **Options considered.**
  - k3s installed directly on the host, plus the documented existing-cluster
    Helm install (`docs/INSTALL-MODES.md`). Needs no code, but drops airgap,
    the upgrade and reinstall logic, and automatic sizing. This stays as the
    fallback if Podman support fails.
  - A new installer mode that drives containerd directly, with no Docker or
    Podman. Linux only, a second way to create clusters, too big for the need.
  - **Podman through its Docker-compatible API. Chosen.** k3d supports Podman
    4+ (experimentally), and the installer keeps all its features.
- **Decision.** Build Podman support into the main installer and release it for
  everyone. It is not a customer-specific build.
- **Goal.** An installer that doesn't depend on a particular engine, with
  Docker and Podman supported equally: the same features (airgap, automatic
  resource sizing, image caching, recovery after reboot) on both, a single
  install design, and as few code changes as possible. It is not "Docker, with
  Podman tolerated".
- **Why the Docker-compatible API is enough.** k3d only works through the
  Docker API, so using Podman's own API would mean replacing k3d. Full support
  comes from choosing the engine once and remembering it, preparing the host,
  not needing the `docker` command, and testing. It does not depend on which
  API we call.
- **What does not change:**
  - the images, how they are built, and the registry: Podman only runs the
    k3s node container and the short-lived k3d-tools container, while the app
    images are pulled by containerd inside the k3s node
  - the airgap bundle format and how it is built (`release_airgap_pack.yml`)
  - the Helm charts
  - exported `pkg/server` signatures (leap-cli depends on them)

### Milestones

| Milestone | Scope | Status |
|---|---|---|
| **M0: tests that decide scope** | Rootful CPU install on RHEL or Rocky 9 with SELinux enforcing (half a day). GPU on a multi-GPU machine, including selecting a single GPU (1 day). Rootless (1 day). | CPU and GPU done 2026-12-13 on EC2 (RHEL 9.8, Podman 5.8.2, SELinux enforcing; GPU on one Tesla T4, not a multi-GPU machine). Rootless not done |
| **M1: full Podman support** | Linux, rootful Podman 4+, CPU, online and airgap, with no `docker` command on the machine | In review (`podman-support`) |
| **M2: GPU** | GPU on Podman: detection, selecting specific GPUs, allocation and isolation, as on Docker today | Moved into M1 (section 9) |
| **M3: rootless** | Rootless Podman. Wanted, not ruled out up front | Decided explicitly from the M0 results and recorded in section 9 |

Not planned: Podman on macOS, Podman's native (libpod) API.

---

## 2. Rules every PR must keep

1. **Docker behavior does not change.** If both engines are installed and
   nothing says otherwise, the installer uses Docker. Existing installs count as
   Docker.
2. **One engine per install.** The engine is chosen once at install, saved in
   the install state (`params.yaml`), and used by every later command. A
   command never quietly switches to a different engine.
3. **All engine access goes through `pkg/docker` and `pkg/k3d`.** Nothing runs
   the `docker` command (once change C1 lands, nothing ever does again). The
   rule in CLAUDE.md about single gateway packages applies.
4. **Podman-specific behavior depends on the detected engine,** never on
   `runtime.GOOS` or on which program happens to be installed.
5. **Changes that need root happen in `leap server prepare`.** `install` and
   `upgrade` never write to `/etc` or run `systemctl`; they check and explain.
6. **No SELinux relabeling** of anything we mount: no `:z` or `:Z`, no
   `chcon`, no `setenforce`. k3d already runs its containers privileged
   (k3d `runtimes/docker/translate.go:127`), and Podman turns SELinux
   separation off for privileged containers. Relabeling would rewrite the
   security labels on customers' dataset folders.
7. **Exported `pkg/server` signatures stay the same.** Add new functions
   instead of changing existing ones (CLAUDE.md, "External-facing stability").
8. **Messages name the engine in use.** No "start Docker Desktop" or "join the
   docker group" hints when the engine is Podman.
9. **Rootless is decided explicitly from the M0 results,** and the decision is
   recorded in section 9. Until then, M1 PRs don't turn it on: rootless gets a
   clear "not supported yet". GPU is decided: it is in M1 (section 9).
10. **Same features on both engines.** Airgap, automatic resource sizing,
    every `--image-caching` method, dataset volumes and recovery after reboot
    work on Podman, or the PR says explicitly which one doesn't and why.
11. **No new CLI flags unless they're needed.** The only planned addition is
    `--container-runtime`, which is needed when both engines are installed.

---

## 3. Change list

Every change below must land in some PR. A PR's description lists the IDs it
covers. "Where" is the expected location, not a rule.

### Engine selection and memory (E)

| ID | Change | Where | Done when |
|---|---|---|---|
| E1 | Detect whether the engine is Docker or Podman | New helper in `pkg/docker` | Podman is recognised from the "Podman Engine" component in the version response. Unit tests use fake version responses for Docker, Podman, and an engine that doesn't answer. |
| E2 | Choose the engine in this order: `--container-runtime docker\|podman` flag, then the engine saved by an earlier install, then `DOCKER_HOST`, then automatic detection. If both engines answer, use Docker and log that choice. | `pkg/server/flags.go` (flag on install, upgrade and reinstall), selection code in `pkg/server` | Table-driven test covers every combination, including both engines answering. Detection times out instead of hanging (see `PREFLIGHT_PING_TIMEOUT`). A rootless Podman socket in M1 gets a clear "not supported yet" message. |
| E3 | Save the engine and its socket in `params.yaml` | `InstallationParams` in `pkg/server/installation_params.go` | A `params.yaml` from an older install, with no engine field, loads as Docker. Test included. |
| E4 | Apply the saved engine before any engine call in **every** command, by setting `DOCKER_HOST` and `DOCKER_SOCK` (k3d mounts `DOCKER_SOCK` into its tools container) | One function in `pkg/server`, called from each entry point | Covers `install`, `upgrade`, `reinstall`, `uninstall`, `run`, `stop`, `check`, `tools`, `reset-password` and `create-manifest` where it uses the engine. leap-cli's entry points go through `pkg/server`, so they get it with no change. The PR lists each command and where the call happens. |
| E5 | Refuse an engine that differs from the saved one on `upgrade`, `run` and `stop`, and point to `reinstall` | `pkg/server` | Clear error, wrapped with `%w`. Nothing is created in the other engine. |

### No `docker` command (C)

| ID | Change | Where | Done when |
|---|---|---|---|
| C1 | Replace every run of the `docker` command with API calls | `pkg/k3d/cluster.go` `getK3dContainers` (`docker ps`), `updateContainerCPU` (`docker update --cpus`), `findMissingImagesInContainerd` (`docker exec ... ctr`); `pkg/k3d/registry.go` `CheckDockerRequirements` (`docker ps`, and `sh -c "docker run --rm <image> df -P /"`, which the grep below misses); `pkg/containerd/prone.go` (`docker exec ... ctr`, 3 places); `pkg/local/gpu.go` `CheckDockerNvidia2Driver` (`docker info`) | `grep -rnE 'exec\.Command|"docker"|docker (run|exec|ps|info|update)' --include='*.go' pkg cmd` finds no `docker` program call (the `sh -c` form included). `ctr` runs through the engine API (`docker.ExecInContainer`: exec create, attach, inspect) and non-zero exit codes are handled. The existing parsing tests (`filterMissingImages`, prune) still pass unchanged. |
| C2 | Replace the checks for a `docker` program with "does the chosen engine answer?" | `pkg/docker/preflight.go` `CheckReady` (`lookPath("docker")`), `pkg/k3d/registry.go` `CheckDockerRequirements` | No `exec.LookPath("docker")` remains. `DISABLE_DOCKER_CHECKS` still works. The preflight tests keep the existing approach of swappable `lookPath`/`pingDaemon` fakes. |

### Podman fixes (F)

| ID | Change | Where | Done when |
|---|---|---|---|
| F1 | Set `DOCKER_SOCK` from a `unix://` `DOCKER_HOST` when it is unset | Part of E4 | Never overrides a `DOCKER_SOCK` the user set. Ignores `tcp://` and `ssh://` hosts. Test included. |
| F2 | Send a properly encoded empty login on the push into Zot instead of `RegistryAuth: "empty auth"`. Docker ignores a header it can't decode; Podman most likely rejects it | `pkg/k3d/registry.go` `CacheImage` | Header is valid base64-encoded JSON (`registry.EncodeAuthConfig(registry.AuthConfig{})`). Airgap still works on Docker. |
| F3 | Image-name matching accepts both `rancher/x:tag` (Docker) and `docker.io/rancher/x:tag` (Podman) | `pkg/docker/docker.go` `GetExistedAndNotExistedImages` (also used by `RemoveImages` and `pkg/server/airgap/load.go`) | Table test with tags in both styles. Without this, every airgap install on Podman reloads the whole image archive. |
| F4 | On Podman airgap installs, check that `127.0.0.1:<registry-port>` is listed as an insecure registry. Docker allows plain HTTP to 127.0.0.0/8 by default; Podman doesn't | Preflight in `pkg/server` or `pkg/k3d` | Reads `/etc/containers/registries.conf` and `registries.conf.d/*.conf`. Respects `--registry-port` (default `DefaultRegistryPort` = 5699). Runs only for airgap, since the push into Zot happens only there (`pkg/server/install.go` `airgapBootstrap`). If the entry is missing, it names the file to create and suggests `sudo leap server prepare`. |
| F5 | `--cpu-limit` works on Podman | `pkg/k3d/cluster.go` `applyCpuLimit` (after C1) | VM evidence: `podman inspect` shows the CPU limit on the node container. If Podman's API can't update a running container, the PR proposes a fallback and says what it is. |
| F6 | GPU on Podman as on Docker, with no setting: when Podman can't give the cluster the GPUs yet, the install asks, then sets up NVIDIA Container Toolkit and its CDI spec; a GPU whose driver is missing or doesn't answer gets a yes/no question that stops for a restart | `pkg/server/gpu_podman.go`, `pkg/local/nvidia.go` | Docker GPU behavior unchanged. Tests included. VM evidence: install, evaluate and upgrade on a GPU. |
| F7 | Messages name the engine in use | `pkg/docker/preflight.go` errors, `pkg/k3d/registry.go` memory and disk messages | No Docker Desktop or docker-group hints on Podman. |
| F8 | Automatic resource sizing and the disk checks read correct values from Podman | Memory: `pkg/server/install.go` (`Info().MemTotal`, used when `--cluster-memory-gb` is 0). Memory and disk checks: `pkg/k3d/registry.go` `CheckDockerRequirements` (`MemTotal`, `DockerRootDir`) | VM evidence: the detected memory matches the host, and the disk check looks at Podman's storage folder (normally `/var/lib/containers/storage`). |
| F9 | Every `--image-caching` method works on Podman, or is refused with a clear message | `pkg/k3d` (`local-volume` is the Linux default, `docker-volume` uses an engine volume, `registry` is used for airgap) | Each method installs successfully on a VM, or the PR documents why one is refused. |

### Host preparation (H)

The `prepare` command lives in leap-cli (`cmd/server/prepare.go`) and calls
helm-charts `pkg/local`. The new logic belongs in helm-charts `pkg/local`, so
leap-cli only adds calls to it.

| ID | Change | Where | Done when |
|---|---|---|---|
| H1 | `install.sh` also runs `leap server prepare` when `podman` is installed, not only `docker` | leap-cli `install.sh` (`prepareServerHost`) | Docker-only hosts behave exactly as before. |
| H2 | Give the `tensorleap` group access to rootful Podman's socket, the way the `docker` group works for Docker, so installs need no sudo | `pkg/local`: a systemd drop-in for `podman.socket` with `SocketGroup=tensorleap` and `SocketMode=0660`, then reload and restart the socket | Idempotent. Doesn't touch Docker. The PR notes that group members get root-equivalent access to the engine, the same as the `docker` group today. |
| H3 | Add the insecure-registry file for Zot | `pkg/local`: `/etc/containers/registries.conf.d/tensorleap.conf` for `127.0.0.1:5699` | Writes our own file only, never edits `registries.conf`. Idempotent. F4 still checks the real `--registry-port` at install time. |
| H4 | Tensorleap comes back after a reboot. k3d creates the node with restart policy `unless-stopped` (k3d `translate.go:96`), and Podman has no background service to restart it | `pkg/local` (enable `podman-restart.service` or add our own unit) or documented `leap server run`, chosen from the M0 reboot test | VM reboot test (T-4) passes with no manual step, or the docs say exactly what to run. |
| H5 | Set `TMPDIR` for `podman.service` to the `tmp` folder of Podman's image store, so loading large airgap archives doesn't fill a RAM-backed `/tmp` or a small root disk | `pkg/local`: drop-in for `podman.service` | Idempotent. Airgap test (T-7) passes on a host where `/tmp` is in RAM. |
| H6 | leap-cli `prepare` calls the new `pkg/local` functions when Podman is present, and leap-cli bumps its helm-charts dependency | leap-cli `cmd/server/prepare.go`, `go.mod` | Release Production's leap-cli dry run passes. Docker hosts unchanged. |

### CI and docs (T)

| ID | Change | Where | Done when |
|---|---|---|---|
| T1 | A Podman install job in CI with **no** `docker` command on the machine | `.github/workflows/_install_server.yml` | `ubuntu-24.04` (Podman 4.9; don't use 22.04, whose Podman 3.4 is too old for k3d). Docker is stopped and its command removed from PATH. Rootful `podman.socket` is running. Same install and pod checks as the Docker job. The Docker job is unchanged and passes. |
| T2 | Podman section in the install docs | `docs/INSTALL.md` | Covers: supported setups (M1), setup steps (`prepare` does most of them), known limits (no GPU, no rootless, no macOS), and the k3s + Helm fallback. |

---

## 4. General checklist (every PR)

**Repo rules (CLAUDE.md)**
- [ ] Logic lives in `pkg/`, and `cmd/` only wires commands together.
- [ ] Errors are wrapped with `fmt.Errorf("...: %w", err)` and include the
      inputs (engine, socket, image). Code branches on errors with
      `errors.Is`/`errors.As`, never by matching strings.
- [ ] `ctx` is the first argument of every call that does I/O. Commands use
      `cmd.Context()`. No `context.Background()` in new code paths.
- [ ] Output goes through `pkg/log`: no `fmt.Printf` and no direct `logrus`.
- [ ] Constants (socket paths, file names, ports) are named at the top of the
      package file, not repeated as magic strings.
- [ ] Tests are table-driven with `t.Run`, use fakes rather than mocks, and
      don't sleep. `go test ./...` and `go test -race ./...` pass.
- [ ] `make check-fmt` and `make lint` pass.

**Docker must not regress**
- [ ] The PR says in one sentence why Docker behavior is unchanged.
- [ ] The existing Docker install job (`_install_server.yml`) passes on the
      branch's build.

**Compatibility and releases**
- [ ] No exported `pkg/server` signature changed. Check with
      `grep -rn "server\.\|local\." ~/repos/leap-cli --include='*.go'`.
- [ ] No chart version bump unless `charts/` changed. The installer patch
      version isn't bumped by hand. No minor-version bump: older CLIs keep
      working with Docker.
- [ ] If leap-cli needs the change, the matching leap-cli PR is linked.

**PR description**
- [ ] Lists the change IDs (section 3) it covers.
- [ ] Lists which tests from section 6 were run, where, and with what result.
- [ ] Is short: at most 100 words for a small diff, 200 otherwise.

---

## 5. What to check in each area

### Engine selection and memory (E1–E5, F1)
- Read the selection code against the order in E2, and look for any other
  place that decides the engine without going through it.
- Search for every engine call that could run before the saved engine is
  applied: `docker.NewClient`, `runtimes.SelectedRuntime`, `k3dCluster.*`, and
  `k3d.*` helpers used by `tools.go` (`ResolveSharedKubeConfig`).
- Uninstall must remove the cluster from the saved engine, even if the user's
  shell points `DOCKER_HOST` somewhere else.
- `params.yaml` stays readable by older CLIs: only add fields, never rename
  them.
- With both engines installed, no command ever creates a second cluster.

### No `docker` command (C1–C2)
- Run the grep from C1, and also look for `"docker"` passed to `exec` through
  a variable.
- Running `ctr` through k3d: a non-zero exit code must become an error that
  includes the output, as the old code did.
- `docker info --format` is replaced by `Info()` fields. Check that those
  fields are filled in under Podman. Podman's Docker-compatible `Info()` can
  fill some fields differently, so record the VM output in the PR.

### Podman fixes (F1–F7)
- F2: confirm with a test or VM evidence that the airgap push into Zot works
  on Docker *and* Podman.
- F3: make sure the fix compares exact names, like `filterMissingImages` does,
  not substrings.
- F4: a custom `--registry-port` must be checked, not only 5699.
- F6: the refusal happens before anything is created.

### Host preparation (H1–H6)
- Every step can run twice with the same result, and does nothing on hosts
  where Podman isn't installed or isn't the engine.
- Never edits files we don't own: we only add drop-ins in `*.d/` folders.
- No SELinux changes (rule 6).
- Uninstall and purge: the PR states whether the drop-ins stay or are
  removed. Default: they stay, and the docs say so.
- `prepare` runs as root; `install` stays non-root (rule 5).

### leap-cli PRs (H1, H6)
- Only the helm-charts dependency and the calls into `pkg/local` change.
  Behavior on Docker hosts is identical.
- Merge order: helm-charts release first, then leap-cli.

### CI (T1)
- Check that the Podman job proves there's no `docker` command: it runs
  `! command -v docker` before installing.
- Airgap on Podman is not run on every CI build (the bundle is tens of GB and
  runners can't be cut off from the network). It runs on the VM for each
  release candidate (T-7).

---

## 6. Test evidence

### Test machines

| ID | Machine | Used for |
|---|---|---|
| ENV-A | RHEL or Rocky 9, SELinux **enforcing**, rootful Podman 5.x (and the customer's version if different), **no `docker` command** | Main target |
| ENV-B | Ubuntu 24.04, rootful Podman 4.9, no `docker` command | Second OS family, Podman 4 |
| ENV-C | The same OS as ENV-A, with Docker | Control: confirms Docker didn't regress and tells OS problems apart from Podman problems |
| ENV-D | Docker **and** Podman both installed | Engine selection (E2–E5) |
| ENV-GPU | Multi-GPU machine (for example g4dn.12xlarge) | M0 GPU test and M2 only |

For airgap, copy the bundle
(`s3://tensorleap-assets/airgap-versions/tl-manifest-<version>-linux-amd64.tar.gz`)
and the CLI onto the machine, then remove all outbound rules from the
instance's security group. SSH keeps working, because security groups allow
replies to inbound connections.

To test a branch build: `GOOS=linux GOARCH=amd64 go build -o leap-server .`,
copy it over, and run `./leap-server install ...`.

### Tests

| ID | Test | Passes when |
|---|---|---|
| T-1 | Online install, CPU: `install --cpu --yes` | "You can now access Tensorleap at" appears, all pods in `tensorleap` are Running, browser login works |
| T-2 | Push and evaluate a small project (`qa-knowledge/08-test-playbooks.md`) | Engine jobs finish and dashboards render. This proves job pods pull from Zot and mount storage |
| T-3 | Install the previous release (`-t <manifest>`), then upgrade | Upgrade finishes and data is kept |
| T-4 | `sudo reboot` | Tensorleap comes back with no manual steps (or exactly the documented step, per H4) |
| T-5 | `stop`, then `run` | Back up |
| T-6 | `uninstall`, then install again | `podman ps -a` and `podman volume ls` show nothing left over |
| T-7 | Airgap with no network: `install --airgap <bundle> --yes`, run twice | Same as T-1 and T-2. The second run doesn't reload images (F3) |
| T-8 | SELinux enforcing during T-1 to T-7 | `getenforce` = Enforcing and `ausearch -m avc -ts boot` shows no denials for our containers |
| T-9 | Networking | Online installs pull through Zot from `public.ecr.aws` (proves DNS from pods). An install with `--proxy-url` works. The ingress host port and the registry port answer from the host |
| T-10 | Engine selection on ENV-D | Default picks Docker. `--container-runtime podman` picks Podman. Later commands with no flag follow the saved engine. A different engine on `upgrade` is refused. No second cluster appears |
| T-11 | Second user in the `tensorleap` group runs `stop`, `run` and `upgrade` without sudo | Works (H2) |
| T-12 | `--cpu-limit 2` | `podman inspect` shows the limit (F5) |
| T-13 | No `docker` command for the whole run on ENV-A and ENV-B | `command -v docker` finds nothing, and every test passes |
| T-14 | The same tests on ENV-C (Docker) | Same results as on `master` |
| T-15 | Install with `-v <host-dir>:<container-dir>` (dataset volume), then run a job that reads it, with SELinux enforcing | The job reads the data. No AVC denials. The folder's SELinux labels are unchanged (`ls -Z` before and after) |
| T-16 | Install once with each `--image-caching` method | Each one works, or is refused as documented (F9) |
| T-17 | Install with no `--cluster-memory-gb` | The detected memory matches `free -b`. The disk check reports Podman's storage folder (F8) |

### Which PRs need which tests

| PR touches | Required tests |
|---|---|
| E* | T-1, T-5, T-10, T-14, plus unit tests |
| C* | T-1, T-2, T-6, T-7, T-13, T-14 |
| F2, F3, F4 | T-7 (twice), T-14 airgap on Docker |
| F5 | T-12, T-14 |
| F8, F9 | T-16, T-17, T-14 |
| H* | T-4, T-8, T-11, T-15 on a freshly prepared machine |
| Before calling M1 supported | All of T-1 to T-17 on ENV-A, ENV-B, ENV-C and ENV-D, then the customer tries the release candidate on their own machine |

---

## 7. Red flags: block the PR

- A new run of the `docker` command, or any code that assumes a `docker`
  program exists.
- The engine chosen from `runtime.GOOS` or from which program is installed.
- Quietly switching from the saved engine to another one.
- `install` or `upgrade` writing to `/etc`, running `systemctl`, or needing
  sudo.
- `:z` or `:Z` on mounts, relabeling, or changing SELinux mode.
- A changed exported `pkg/server` signature.
- Docker behavior changes, for example Podman chosen when both engines are
  installed.
- Rootless turned on for Podman before its decision is recorded in section 9.
- A feature that quietly doesn't work on Podman (airgap, resource sizing, an
  image-caching method, dataset volumes, recovery after reboot) without the PR
  saying so (rule 10).
- Unit tests that need a real Docker or Podman to pass `go test ./...`.
- Claims of Podman behavior with no VM evidence. Several points in this
  project come from reading code, not from running it (section 9).

---

## 8. Decided after M0; don't request these in M1 PRs until the decision is recorded

The M0 tests must answer these questions, and the decision goes into section 9.

- **GPU on Podman (M2).** Decided: moved into M1 (section 9). The M0 test was
  to show:
  - detection works
  - `--gpus all` works
  - `--gpu-devices 1` exposes only GPU 1 (selection and isolation,
    `pkg/k3d/cluster.go:532-544`)
  - the GPU count the NVIDIA plugin reports matches
- **Rootless Podman (M3).** The M0 test must answer each known conflict:
  - A rootless cluster belongs to one Linux user, which breaks the shared
    install model in `MULTI-USER.md`. This is a product decision, not only a
    technical one.
  - Elasticsearch needs `vm.max_map_count` set on the host (`prepare` could do
    it).
  - k3s needs cgroup v2 delegation.
  - Ports below 1024 aren't available.
  - Files on the host end up owned by mapped user IDs.

Not planned: Podman on macOS, and Podman's native (libpod) API, because k3d
only works through the Docker API.

---

## 9. Open questions and unverified points

Update this list as answers come in. A PR that depends on one of these must
include the VM evidence that settles it.

**For the customer**
- [ ] Which OS and version, and which Podman version?
- [ ] Do they need rootless? This decides M3.
- [ ] Do they need GPU? This decides M2.

**Decisions from M0 (fill in with the evidence)**
- [x] GPU on Podman: in M1, with no setting (product decision, 2026-12-13). Evidence on EC2 (one Tesla T4): install with CDI, an evaluate on the GPU, `install` again, upgrade, and the restart flow. Not verified: selecting one GPU on a multi-GPU host.
- [ ] Rootless: M3 / deferred, because ...

**Known only from reading code (confirm in M0 or in the PR that depends on it)**
- [x] k3s runs reliably inside rootful Podman with SELinux enforcing (EC2, RHEL 9.8).
- [ ] Podman rejects the `"empty auth"` push header (F2).
- [x] Podman's Docker-compatible image load writes to a temp file first (H5): an 18.8 GB airgap file buffered 69 GB.
- [x] `podman-restart.service` restarts containers with restart policy
      `unless-stopped` (H4): not relied on; the installer adds its own restart unit.
- [x] Podman's API can update the CPU limit of a running container (F5): through its own update endpoint; Podman 4 forgets it on restart, and a running GPU node can't be updated.
- [ ] k3d's DNS fix (`FixDockerDns`, `K3D_FIX_DNS`) does no harm under
      Podman's DNS service (aardvark-dns) (T-9).
- [x] Podman honors k3d's GPU request (M2): only in CDI form, which the installer sends. GPU selection on a multi-GPU host: not verified.
