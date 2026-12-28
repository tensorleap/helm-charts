# GitHub Actions Workflows & Actions Diagram

## Overview

This document describes all GitHub Actions workflows and reusable actions in the `.github` folder.

## Workflows Overview

### Main Release Workflows
- **`release_candidate.yml`** - Creates RC branch, bumps version, releases charts and RC manifest, then publishes the RC's leap-cli as a prerelease
- **`release_production.yml`** - Preflight checks (contracts, installer version, leap-cli dry run), then removes RC suffix, pins image tags to the release version, tags the installer module, releases charts and production manifest, generates release notes, releases leap-cli and the airgap pack, installs the exact manifest + CLI pair, notifies Slack
- **`patch.yml`** - Manual patch workflow: Bumps the patch version (or only the RC suffix when `bump` is unchecked), releases charts and manifest, then publishes the RC's leap-cli as a prerelease

### Supporting Workflows
- **`_install_server.yml`** - Reusable workflow to install Tensorleap server using leap-cli
- **`_release_cli.yml`** ("Release CLI") - Releases leap-cli for a production version, or as a prerelease for a release candidate (callable + manual; dry-run mode)
- **`release_airgap_pack.yml`** - Builds and uploads airgap pack to S3 (callable + manual)
- **`update_images.yml`** - Waits for web-ui build, lists the Done Jira tickets in `RELEASE_TICKETS.txt` and tags them "Next release", updates image tags in charts, records leap-cli's master commit for the weekly sweep and the next RC
- **`ecr_public_cleanup.yml`** - Weekly (Sunday night) and manual: deletes feature-branch / untagged / master images at least 30 days old from the public ECR registry; manual runs are dry run by default

### CI Workflows
- **`ci.yml`** - CI on push to master: Installs server from local Go build
- **`go_ci.yml`** - CI for Go code (format check, build, lint, test)

### Reusable Actions
- **`actions/release-chart/action.yml`** - Releases Helm charts using chart-releaser
- **`actions/release-manifest/action.yml`** - Generates and releases installation manifest

---

## Release Flow Overview

```
┌─────────────────────────────────────────────────────────────────────────────┐
│                         RELEASE FLOW OPTIONS                                │
├─────────────────────────────────────────────────────────────────────────────┤
│                                                                             │
│  Option 1: Full RC Flow                                                     │
│  ─────────────────────                                                      │
│  update_images.yml → release_candidate.yml → (test) → release_production   │
│                                                                             │
│  Option 2: Direct Production (from RC branch)                               │
│  ────────────────────────────────────────────                               │
│  release_production.yml (from branch X.X.X with -rc suffix)                 │
│                                                                             │
│  Option 3: Direct Production (from master)                                  │
│  ────────────────────────────────────────────                               │
│  release_production.yml (from master, no -rc suffix to remove)              │
│                                                                             │
│  Option 4: Patch Flow (after failed RC)                                     │
│  ──────────────────────────────────────                                     │
│  patch.yml → (test) → release_production.yml                                │
│                                                                             │
└─────────────────────────────────────────────────────────────────────────────┘
```

---

## Workflow: `release_candidate.yml`

**Purpose:** Create a release candidate with versioned charts and manifest.

**Triggers:**
- `workflow_call` (called by other workflows)
- `workflow_dispatch` (manual)

**Inputs:**
- `custom_tag_prefix` (optional): Custom tag prefix for manifest

**Flow:**

```
┌───────────────────────────────────────────────────────────────┐
│                  📦 release_candidate.yml                     │
│                  (Manual or Called)                           │
└──────────────────────┬────────────────────────────────────────┘
                       │
                       ▼
┌─────────────────────────────────────────────────────────────────┐
│ Job: release                                                    │
│   ├─ Checkout repository                                        │
│   ├─ Configure Git identity                                     │
│   ├─ Checkout RC branch (make checkout-rc-branch)               │
│   │   └─ From master: creates branch X.X.X with version X.X.X-rc.0│
│   │   └─ From branch: bumps RC version (X.X.X-rc.0 → X.X.X-rc.1)│
│   ├─ Create external RC branches (every RC from master;         │
│   │   existing branches are left as they are)                   │
│   │   └─ engine/node-server/web-ui: at the commits charts pin   │
│   │   └─ leap-cli: at the commit in leap-cli-pinned-commit      │
│   ├─ Set up Helm                                                │
│   ├─ Extract image names (make build-helm, make update-images)  │
│   ├─ Get chart version                                          │
│   ├─ Commit changes                                             │
│   ├─ Release Charts (release-chart action)                      │
│   └─ Release RC Manifest (release-manifest action)              │
└──────────────────────┬──────────────────────────────────────────┘
                       │
                       ▼
┌─────────────────────────────────────────────────────────────────┐
│ Job: release-cli (newest version, RC on its version branch)     │
│   └─ Uses _release_cli.yml with release_candidate: X.X.X-rc.N   │
│       └─ leap-cli v0.0.N-rc.M, a prerelease                     │
└──────────────────────┬──────────────────────────────────────────┘
                       │
                       ▼
┌─────────────────────────────────────────────────────────────────┐
│ Job: install-server                                             │
│   └─ Uses _install_server.yml with tag from release job         │
│       └─ cli_tag: the prerelease just published (the dry run's  │
│          binary when there is none)                             │
└─────────────────────────────────────────────────────────────────┘
```

Before `release`, the `preflight` and `cli-dry-run` jobs run the checks described
in `DEVELOPER-GUIDE.md` ("What a release candidate checks").

**Outputs:**
- RC branch name (e.g., `1.5.9`)
- Chart version (e.g., `1.5.9-rc.0`)
- Manifest release with tag (e.g., `1.5.9-rc.0`)
- leap-cli prerelease (e.g., `v0.0.170-rc.1`) for the people testing the RC

---

## Workflow: `release_production.yml`

**Purpose:** Release a production version in one run. That covers the charts,
the manifest, release notes, the airgap pack and, when this is the newest
version, a matching leap-cli.

**Triggers:**
- `workflow_dispatch` (manual) - Run from an RC/patch branch (`X.X.X`). Only one
  run at a time (`concurrency: release-production`).

**Inputs:**
- `release_cli` (checkbox, default checked): also release leap-cli. It is
  skipped automatically when `X.X.X` is older than the latest `manifest-*`
  release, so a hotfix on an older line never replaces the latest CLI.

> Releasing from `master` no longer works. The image tags on master carry the
> `master-` prefix and there is no matching `X.X.X-<sha>` image in ECR. The
> preflight also refuses any branch whose name isn't the chart version. Cut a
> branch with `release_candidate.yml` (or `patch.yml`) and release from it.

**Flow:**

```
┌───────────────────────────────────────────────────────────────┐
│                  🚀 release_production.yml                    │
│                  (Manual Trigger)                             │
│                  Run from: RC/patch branch (X.X.X)            │
└──────────────────────┬────────────────────────────────────────┘
                       │
                       ▼
┌─────────────────────────────────────────────────────────────────┐
│ Job: preflight (publishes nothing)                              │
│   ├─ Get release version (must equal the branch name)           │
│   ├─ Decide whether to release leap-cli                         │
│   │   └─ release_cli input, and X.X.X ≥ latest manifest-*       │
│   ├─ Check api-client (scripts/check-release-contracts.sh)      │
│   │   └─ web-ui's api-client pin vs the node-server version     │
│   │      at the commits being shipped                           │
│   └─ Plan the installer version (dry run)                       │
└──────────────────────┬──────────────────────────────────────────┘
                       │
                       ▼
┌─────────────────────────────────────────────────────────────────┐
│ Job: cli-dry-run (only when releasing leap-cli)                 │
│   └─ Uses _release_cli.yml with dry_run: true                   │
│       └─ A CLI that doesn't build or test stops the release     │
└──────────────────────┬──────────────────────────────────────────┘
                       │
                       ▼
┌─────────────────────────────────────────────────────────────────┐
│ Job: release-production                                         │
│   ├─ Checkout repository                                        │
│   ├─ Configure Git identity                                     │
│   ├─ Remove -rc.x suffix (make remove-rc-suffix)                │
│   │   └─ X.X.X-rc.0 → X.X.X                                    │
│   ├─ Get chart version                                          │
│   ├─ Pin image tags to the release version                      │
│   │   └─ master-<sha> → X.X.X-<sha> (engine, engine-generic,   │
│   │      node-server, web-ui); pippin stays on master-<sha>     │
│   │   └─ Fails if the version-prefixed tag is not in ECR        │
│   ├─ Set the installer version (resolve-installer-version.sh)   │
│   │   └─ reuse or create v<version.go>, or bump version.go to   │
│   │      the next free patch when the tag holds other code      │
│   ├─ Set up Helm                                                │
│   ├─ Extract image names (make build-helm, make update-images)  │
│   ├─ Commit version changes                                     │
│   ├─ Tag the installer module (vA.B.N)                          │
│   ├─ Release Charts (release-chart action)                      │
│   ├─ Release Manifest (release-manifest action)                 │
│   │   └─ Tag: manifest-X.X.X                                   │
│   ├─ Set up Python                                              │
│   ├─ Generate Release Notes & Update Jira fixVersion            │
│   │   └─ the tickets in this branch's RELEASE_TICKETS.txt       │
│   ├─ Commit Release Notes                                       │
│   ├─ Publish Release Notes to master                            │
│   └─ Notify Slack - Release Complete                            │
└──────────────┬──────────────────────────────┬───────────────────┘
               │                              │
               ▼                              ▼
┌──────────────────────────────┐ ┌──────────────────────────────┐
│ Job: release-cli             │ │ Job: release-airgap          │
│   └─ Uses _release_cli.yml   │ │   └─ Uses                    │
│       └─ leap-cli v0.0.N     │ │      release_airgap_pack.yml │
│                              │ │   then notify-slack-airgap   │
└──────────────┬───────────────┘ └──────────────┬───────────────┘
               └──────────────┬─────────────────┘
                              ▼
┌─────────────────────────────────────────────────────────────────┐
│ Job: install-server                                             │
│   └─ Uses _install_server.yml                                   │
│       ├─ tag: manifest-X.X.X                                    │
│       └─ cli_tag: the leap-cli just released (latest if none)   │
└─────────────────────────────────────────────────────────────────┘

Job: notify-slack-cli posts the leap-cli result, or why it was skipped, and the
contracts line in the release thread.
```

**Outputs:**
- Production manifest release (`manifest-X.X.X`)
- Installer module tag (`vA.B.N`)
- leap-cli release (`v0.0.N`), committed on leap-cli branch `X.X.X`
- Airgap pack uploaded to S3
- Release notes updated, listing the tickets in the branch's `RELEASE_TICKETS.txt`
- Jira fixVersion created (as released) and set on those tickets
- Slack notification

---

## Workflow: `_release_cli.yml` ("Release CLI")

**Purpose:** Release leap-cli for a production version. The CLI pins that
release's exact installer code and node-server API. For a release candidate it
publishes the same CLI as a prerelease, `v0.0.N-rc.M`.

**Triggers:**
- `workflow_call`: Release Production calls it twice, once as a dry run before
  anything is published and once for real. Release Candidate and Patch call the
  dry run before they publish an RC, then call it with `release_candidate` set.
- `workflow_dispatch` (manual): re-run a failed CLI release, or ship a CLI-only
  fix cherry-picked onto the newest leap-cli version branch.

**Inputs:**
- `tensorleap_version` (required): the Tensorleap (product) version, e.g.
  `1.6.86`. It is also the version branch name in helm-charts and leap-cli. It
  is not the CLI version: the CLI keeps its own `v0.0.N` numbering and gets the
  next number.
- `dry_run` (default `false` when called, `true` when dispatched): regenerate,
  build and test only; push nothing.
- `release_candidate` (optional, ignored on a dry run): the RC to publish a
  prerelease CLI for, e.g. `1.6.120-rc.1`. The head of the version branch must
  be that RC.

**Flow:**

```
┌─────────────────────────────────────────────────────────────────┐
│ Job: release-cli (one real release at a time)                   │
│   ├─ Check out helm-charts tooling + the X.X.X release branch   │
│   ├─ Refuse an unreleased or older version (real run only)      │
│   │   └─ RC: refuse a branch head that is not that RC           │
│   ├─ Check out leap-cli X.X.X (no branch: its pinned commit)    │
│   ├─ Regenerate pkg/tensorleapapi (regen-leap-cli-api.sh)       │
│   │   └─ swagger.json from the shipped node-server image,       │
│   │      node-server's own generator script at the same commit  │
│   ├─ Pin the installer module                                   │
│   │   ├─ dry run: replace with the release checkout             │
│   │   ├─ real run: go get helm-charts@vA.B.N (must match code)  │
│   │   └─ RC: go get helm-charts@<the RC's commit>               │
│   ├─ Build and test leap-cli                                    │
│   ├─ Tag the skills and pin leap-cli to them                    │
│   │   └─ skills-vN; RC: skills-vN-rc.M (resolve-skills-ref.sh)  │
│   ├─ Commit to leap-cli X.X.X and push (real run only)          │
│   │   └─ RC: commit only - the tag holds it, not the branch     │
│   ├─ Decide the leap-cli version: the next v0.0.N, or the tag   │
│   │   already on HEAD (a dry run reports it; a real run pushes) │
│   │   └─ RC: the next v0.0.N-rc.M (resolve-cli-rc-tag.sh)       │
│   ├─ Summarize: leap-cli v0.0.N for Tensorleap X.X.X            │
│   ├─ Wait for leap-cli's "Create release" (real run only)       │
│   └─ Check the released leap-cli (check-cli-release.sh)         │
│       └─ the published binary reports this version and ships    │
│          the pinned skills tag; an RC's CLI is a prerelease     │
└─────────────────────────────────────────────────────────────────┘
```

**Outputs:** `cli_tag` (e.g. `v0.0.163`, or `v0.0.164-rc.0` for a release
candidate), `cli_note`, `installer_version`, `api_version`, `skills_ref`

---

## Workflow: `patch.yml`

**Purpose:** Release a patch of the version branch it is dispatched from, after test failures.

**Triggers:**
- `workflow_dispatch` (manual)

**Inputs:**
- `bump` (checkbox, default checked): which number gets bumped.
  - checked — the **version number**: `1.6.57-rc.1` → `1.6.58-rc.0`, cutting branch `1.6.58`
  - unchecked — the **rc number** only: `1.6.57-rc.1` → `1.6.57-rc.2`, staying on branch `1.6.57`
- `custom_tag_prefix` (optional): Custom tag prefix for manifest

**Flow:**

```
┌───────────────────────────────────────────────────────────────┐
│                  🔧 patch.yml                                 │
│                  (Manual Trigger)                             │
└──────────────────────┬────────────────────────────────────────┘
                       │
                       ▼
┌─────────────────────────────────────────────────────────────────┐
│ Job: patch                                                      │
│   ├─ Checkout repository                                        │
│   ├─ Configure Git identity                                     │
│   ├─ Checkout patch branch (make checkout-patch-branch)         │
│   │   ├─ bump:    X.X.57-rc.* → X.X.58-rc.0, branch X.X.58     │
│   │   └─ no bump: X.X.57-rc.1 → X.X.57-rc.2, branch X.X.57     │
│   ├─ Get new version                                            │
│   ├─ Create external patch branches (engine/node-server/web-ui) │
│   ├─ Notify Slack (only when the branch was just created)       │
│   ├─ Update charts with branch images                           │
│   ├─ Set up Helm                                                │
│   ├─ Extract image names                                        │
│   ├─ Validate images.txt (make validate-images)                 │
│   ├─ Commit version changes                                     │
│   ├─ Release Charts (release-chart action)                      │
│   └─ Release Manifest (release-manifest action)                 │
└──────────────────────┬──────────────────────────────────────────┘
                       │
                       ▼
┌─────────────────────────────────────────────────────────────────┐
│ Job: release-cli (newest version only)                          │
│   └─ Uses _release_cli.yml with release_candidate: X.X.X-rc.N   │
│       └─ leap-cli v0.0.N-rc.M, a prerelease                     │
└──────────────────────┬──────────────────────────────────────────┘
                       │
                       ▼
┌─────────────────────────────────────────────────────────────────┐
│ Job: install-server                                             │
│   └─ Uses _install_server.yml with new RC tag                   │
│       └─ cli_tag: the prerelease just published (the dry run's  │
│          binary when there is none)                             │
└─────────────────────────────────────────────────────────────────┘
```

---

## Workflow: `_install_server.yml`

**Purpose:** Reusable workflow to install Tensorleap server for validation.

**Triggers:**
- `workflow_call` only (reusable)

**Inputs:**
- `tag` (optional): Manifest tag to install (empty = latest)
- `cli_tag` (optional): leap-cli release to install (empty = latest). Release
  Production passes the CLI it just released; Release Candidate and Patch pass
  the RC's prerelease CLI.

**Flow:**

```
┌─────────────────────────────────────────────────────────────────┐
│ Job: install-server (timeout: 30 minutes)                       │
│   ├─ Install leap-cli                                           │
│   │   └─ curl install.sh from leap-cli repo (TAG=cli_tag)       │
│   │   └─ Validate success                                       │
│   └─ Install Tensorleap server                                  │
│       └─ leap server install -t <tag>                           │
│       └─ Validate success                                       │
└─────────────────────────────────────────────────────────────────┘
```

**Used by:**
- `release_candidate.yml`
- `release_production.yml`
- `patch.yml`

---

## Workflow: `update_images.yml`

**Purpose:** Update image tags in charts when new images are available.

**Triggers:**
- `workflow_dispatch` (manual)

**Flow:**

```
┌─────────────────────────────────────────────────────────────────┐
│ Job: wait-for-stable-images                                     │
│   └─ Wait for web-ui build (tag-public-ecr-image-as-stable)     │
└──────────────────────┬──────────────────────────────────────────┘
                       │
                       ▼
┌─────────────────────────────────────────────────────────────────┐
│ Job: update-images                                              │
│   ├─ Checkout repository                                        │
│   ├─ Configure Git                                              │
│   ├─ Install js-yaml                                            │
│   ├─ List the tickets of the next release (master only)         │
│   │   ├─ Done EN / NGNB tickets with no fix version             │
│   │   ├─ Write RELEASE_TICKETS.txt                              │
│   │   └─ Set fix version "Next release" on them in Jira         │
│   ├─ Update charts (GitHub Script)                              │
│   │   ├─ Get latest image tags: engine, node-server, web-ui     │
│   │   ├─ Update values.yaml files                               │
│   │   ├─ Bump chart versions                                    │
│   │   ├─ Update *-latest-image files                            │
│   │   └─ Record leap-cli master in leap-cli-pinned-commit       │
│   ├─ Extract image names (make build-helm, make update-images)  │
│   └─ Commit changes (the pins and RELEASE_TICKETS.txt together) │
└─────────────────────────────────────────────────────────────────┘
```

### Which tickets a release lists

`RELEASE_TICKETS.txt` is the list of Jira tickets (projects EN and NGNB) whose
code is in the images a branch pins.

1. **Update Images** asks Jira for the Done tickets with no fix version before
   it reads the product masters, so a ticket on the list was Done before its
   code was pinned. A Done ticket with an open pull request is left for a later
   run. The list is committed with the pins, and the tickets get the fix
   version "Next release".
2. **Release Candidate** cuts the version branch from master, so the branch
   carries the list as it was at the cut. Later Update Images runs change the
   list on master only.
3. **Release Production** lists the tickets of its own branch's list in the
   release notes and replaces "Next release" with the release number. A ticket
   tagged "Next release" after the cut is not on the branch's list and keeps
   "Next release" for a later release.

Release Production also reads the product repos:

- A ticket named by a commit that is on a version branch and not on master (a
  backport) joins the release.
- A listed ticket named by a master commit that the release does not have is
  held for the next release.

Commits that name no ticket are not seen by either check. To list a ticket by
hand, add its key to `RELEASE_TICKETS.txt` on the version branch, or set its
fix version to the release number in Jira.

The first Update Images run with this flow lists every Done ticket that has no
fix version, old ones included, so the first release cut after it lists them
all once. From then on a run lists only the tickets done since the run before.

---

## Workflow: `release_airgap_pack.yml`

**Purpose:** Build and upload airgap installation package to S3.

**Triggers:**
- `workflow_call` (called by `release_production.yml`)
- `workflow_dispatch` (manual)

**Inputs:**
- `manifest_name` (optional): Name of the manifest

**Flow:**

```
┌─────────────────────────────────────────────────────────────────┐
│ Job: build (runs-on: ubuntu-32-cores)                           │
│   ├─ Checkout repository                                        │
│   ├─ Configure AWS credentials                                  │
│   ├─ Set up Go                                                  │
│   ├─ Check format (make check-fmt)                              │
│   ├─ Get tensorleap chart version                               │
│   ├─ Save manifest version                                      │
│   ├─ Build Airgap Pack (go run . pack)                          │
│   ├─ Upload to S3                                               │
│   │   └─ s3://tensorleap-assets/airgap-versions/tl-<manifest>-linux-amd64.tar.gz│
│   ├─ Checkout to index branch                                   │
│   ├─ Update index (node generate-airgap-versions.js)            │
│   └─ Commit changes                                             │
└─────────────────────────────────────────────────────────────────┘
```

---

## Workflow: `ecr_public_cleanup.yml`

**Purpose:** Delete images from `public.ecr.aws/tensorleap` on request. ECR Public has no lifecycle policies, so nothing else ever removes the images every branch build pushes there. The logic is in `scripts/ecr-public-cleanup.py` (also runnable locally via `make ecr-public-cleanup`); the workflow wires inputs, the `helm-charts` IAM user credentials and reporting around it.

**Triggers:**
- `schedule`: every Sunday 20:00 UTC (23:00 Israel summer time). A scheduled run is a **real deletion** with the defaults: all four repos, `feature,untagged,master`, at least 30 days old, chart pins protected.
- `workflow_dispatch` (manual) with inputs: `repos` (`all` = engine, engine-generic, node-server, web-ui, or a subset; nothing else can be cleaned), `classes` (`feature,untagged,master` by default; `version` images such as `1.6.72-<sha>` are never deletable), `older_than_days` (default 30, **hard minimum 30**, enforced by both the workflow and the script), `dry_run` (default checked), `confirm` (must be `DELETE FROM PUBLIC ECR` for a real run), `protect_chart_pins` (default checked: the tags in `*-latest-image` on master are never deleted)

**Flow:**

```
┌─────────────────────────────────────────────────────────────────┐
│ Job: cleanup (concurrency group: ecr-public-cleanup)            │
│   ├─ Validate inputs (floor 30 days; manual real run needs confirm)│
│   ├─ Configure AWS credentials (helm-charts IAM user, us-east-1)│
│   ├─ Build keep-file from *-latest-image (if protect_chart_pins)│
│   ├─ Run scripts/ecr-public-cleanup.py                          │
│   │   ├─ describe-images per repo, classify by tags             │
│   │   ├─ dry run: write candidates.csv / summary.md, stop       │
│   │   └─ real run: batch-delete-image, indexes before children  │
│   ├─ Append summary.md to the job summary                       │
│   └─ Upload reports artifact (90 days)                          │
└─────────────────────────────────────────────────────────────────┘
```

**Key Points:**
- Deleting a digest removes all of its tags, so an image is classified by its strictest tag: `version` > `master` > `feature`; `untagged` has no tags.
- Recommended order for a real run: `web-ui`, then `node-server`, then `engine,engine-generic`; always dry-run first and read the artifact.

---

## Workflow: `ci.yml`

**Purpose:** CI workflow that installs server from local Go build.

**Triggers:**
- `push` to `master` branch

**Flow:**

```
┌─────────────────────────────────────────────────────────────────┐
│ Job: install-server-local-build (runs-on: ubuntu-16-cores)      │
│   ├─ Checkout                                                   │
│   ├─ Set up Go                                                  │
│   └─ Install Tensorleap Server from local build                 │
│       └─ go run . install --local                               │
└─────────────────────────────────────────────────────────────────┘
```

---

## Workflow: `go_ci.yml`

**Purpose:** CI for Go code quality.

**Triggers:**
- `push` (on changes to: `go.mod`, `go.sum`, `main.go`, `cmd/**`, `pkg/**`)

**Flow:**

```
┌─────────────────────────────────────────────────────────────────┐
│ Job: build                                                      │
│   ├─ Checkout                                                   │
│   ├─ Set up Go                                                  │
│   ├─ Check format (make check-fmt)                              │
│   ├─ Build (go build .)                                         │
│   ├─ Lint (golangci-lint)                                       │
│   └─ Test (make test)                                           │
└─────────────────────────────────────────────────────────────────┘
```

---

## Reusable Actions

### 1. `actions/release-chart/action.yml`

**Purpose:** Release Helm charts using chart-releaser-action.

**Inputs:**
- `github_token` (required): GitHub token for authentication
- `branch` (required): Branch to checkout and release from

**Steps:**
1. Checkout branch with `ref: ${{ inputs.branch }}` (gets latest commits)
2. Configure Git
3. Run chart-releaser-action
   - Packages charts from `charts/` directory
   - Creates GitHub releases with `.tgz` packages
   - Updates ONLY `index.yaml` on `index` branch

**Used by:**
- `release_candidate.yml`
- `release_production.yml`
- `patch.yml`

---

### 2. `actions/release-manifest/action.yml`

**Purpose:** Generate and release installation manifest.

**Inputs:**
- `github_token` (required): GitHub token for authentication
- `custom_tag_prefix` (optional): Custom tag prefix (default: empty)
- `manifest_output` (optional): Output filename (default: `manifest.yaml`)
- `branch` (optional): Branch to checkout

**Steps:**
1. Checkout repository
2. Set up Go
3. Get tensorleap chart version
4. Get tensorleap-infra chart version
5. Set manifest version tag
6. Create installation manifest (`go run . create-manifest`)
7. Print chart versions and manifest content
8. Create GitHub release with manifest artifact

**Used by:**
- `release_candidate.yml`
- `release_production.yml`
- `patch.yml`

---

## Workflow Dependencies

```
release_candidate.yml
    ├─ actions/release-chart
    ├─ actions/release-manifest
    └─ _install_server.yml

release_production.yml
    ├─ actions/release-chart
    ├─ actions/release-manifest
    ├─ release_airgap_pack.yml
    └─ _install_server.yml

patch.yml
    ├─ actions/release-chart
    ├─ actions/release-manifest
    └─ _install_server.yml

update_images.yml (standalone)

release_airgap_pack.yml (standalone or called)

ci.yml (standalone, triggered on push to master)

go_ci.yml (standalone, triggered on push to Go files)
```

---

## Mermaid Diagram: Complete Release Flow

```mermaid
graph TD
    subgraph "Option 1: RC Flow"
        UI[update_images.yml] --> RC[release_candidate.yml]
        RC --> RC1[Checkout RC branch]
        RC1 --> RC2[Bump to X.X.X-rc.0]
        RC2 --> RC3[Release Charts]
        RC3 --> RC4[Release RC Manifest]
        RC4 --> RC5[Install Server Test]
        RC5 --> Test{Manual Test}
        Test -->|Pass| Prod
        Test -->|Fail| Patch
    end

    subgraph "Patch Flow"
        Patch[patch.yml] --> P1[bump: X.X.57-rc.* → X.X.58-rc.0<br/>no bump: X.X.57-rc.1 → rc.2]
        P1 --> P2[Release Charts]
        P2 --> P3[Release Manifest]
        P3 --> P4[Install Server Test]
        P4 --> Test
    end

    subgraph "Production Release"
        Prod[release_production.yml] --> Prod1[Remove -rc suffix]
        Prod1 --> Prod2[Release Charts]
        Prod2 --> Prod3[Release Manifest]
        Prod3 --> Prod4[Release Notes + Jira]
        Prod4 --> Prod5[Slack Notification]
        Prod5 --> Airgap[release_airgap_pack.yml]
        Airgap --> Install[Install Server Test]
        Install --> Done([✅ Release Complete])
    end

    subgraph "CI Pipelines"
        Push[Push to master] --> CI[ci.yml]
        CI --> CI1[Install from local build]
        
        GoPush[Push Go files] --> GoCI[go_ci.yml]
        GoCI --> GoCI1[Build, Lint, Test]
    end

    style Done fill:#d4edda
    style Test fill:#fff3cd
```

---

## Key Points

### Branch Naming
- **RC Branches**: Named as version number (e.g., `1.5.9`)
- **Version with RC suffix**: `1.5.9-rc.0`, `1.5.9-rc.1`, etc.
- **Production version**: `1.5.9` (no suffix)

### Version Handling
- **RC Versions**: Created by `release_candidate.yml` or bumped by `patch.yml`
- **Production Versions**: RC suffix removed by `release_production.yml`
- **Both flows work from master**: `remove-rc-suffix` gracefully handles no suffix

### Charts & Manifests
- **Charts**: Released using chart-releaser-action, stored in `index` branch
- **Index branch**: Contains ONLY `index.yaml` (Helm repo metadata)
- **Manifests**: Tagged releases (e.g., `manifest-1.5.9`, `1.5.9-rc.0`)

### Validation
- **Install Server**: Validates releases by installing via leap-cli
- **Helm Validation**: Charts validated in `patch.yml`
- **Images Validation**: `make validate-images` checks images.txt

### Notifications
- **Slack**: Production releases notify `#releases` channel
- **Jira**: Update Images tags Done tickets "Next release"; Release Production gives the tickets of its branch's `RELEASE_TICKETS.txt` the release number
