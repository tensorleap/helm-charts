#!/usr/bin/env bash
#
# Tag the leap-cli of a release candidate: v0.0.N-rc.M at the checkout's HEAD.
#
# A production CLI is the next v0.0.N. The CLI of a release candidate is a
# prerelease of that number, so leap-cli's "Create release" publishes it as a
# prerelease and install.sh and `leap cli upgrade`, which follow the latest
# release, never hand it out. RC users install it by name:
#   curl -sL https://raw.githubusercontent.com/tensorleap/leap-cli/master/install.sh | TAG=v0.0.N-rc.M bash
#
# M is a counter and not the Tensorleap rc number: two version lines can be in
# RC at once (1.6.119-rc.1 and 1.6.120-rc.1) and both take rc tags of the same
# next v0.0.N. The Tensorleap RC is named in the tag message.
#
#   reuse   an rc tag already holds exactly this code (a re-run) -> that tag
#   create  none does -> the next free v0.0.N-rc.M, pushed
#
# The commit at HEAD is pushed with the tag only, never to the version branch:
# the production release of that branch makes its own commit, and compares its
# output fields with the previous production CLI, not with an RC.
#
# Usage (HEAD holds what the CLI ships, committed; the checkout's credentials
# must be allowed to push tags):
#   RELEASE_CANDIDATE=1.6.120-rc.1 scripts/resolve-cli-rc-tag.sh <leap-cli checkout>
#   DRY_RUN=1 ...   # plan only; push nothing
#
# DETAILS (installer, API and skills versions) goes into the tag message when
# set. Writes cli_tag and note to $GITHUB_OUTPUT when set.

set -euo pipefail
# shellcheck source-path=SCRIPTDIR source=lib/release-common.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/release-common.sh"

DRY_RUN="${DRY_RUN:-}"
RELEASE_CANDIDATE="${RELEASE_CANDIDATE:-}"

leap_cli="${1:-}"
[ -n "$leap_cli" ] || die "usage: RELEASE_CANDIDATE=<X.Y.Z-rc.N> $0 <leap-cli checkout>"
[ -f "$leap_cli/go.mod" ] || die "$leap_cli is not a leap-cli checkout"
[[ "$RELEASE_CANDIDATE" =~ ^[0-9]+\.[0-9]+\.[0-9]+-rc\.[0-9]+$ ]] \
  || die "RELEASE_CANDIDATE must name the release candidate, e.g. 1.6.120-rc.1 (got '${RELEASE_CANDIDATE}')"

# Read the tags from the remote, so a stale checkout can't hide one, and bring
# the rc tags in to compare their code.
remote_tags="$(git -C "$leap_cli" ls-remote --tags origin 'refs/tags/v0.0.*')" \
  || die "cannot list the tags of tensorleap/leap-cli"
git -C "$leap_cli" fetch --quiet --tags --force origin \
  || die "cannot fetch the tags of tensorleap/leap-cli"

# Only the v0.0.N line counts: stray v0.89, v0.10.14 and 0.0.90 tags sort above it.
last="$(sed -n 's#.*refs/tags/v0\.0\.\([0-9][0-9]*\)$#\1#p' <<<"$remote_tags" | sort -n | tail -1)"
[ -n "$last" ] || die "found no v0.0.N tags in tensorleap/leap-cli"
next="v0.0.$((last + 1))"

tree="$(git -C "$leap_cli" rev-parse 'HEAD^{tree}')"
tag=""
while read -r candidate; do
  [ -n "$candidate" ] || continue
  if [ "$(git -C "$leap_cli" rev-parse -q --verify "refs/tags/${candidate}^{tree}" || true)" = "$tree" ]; then
    tag="$candidate"
    break
  fi
done < <(sed -n 's#.*refs/tags/\(v0\.0\.[0-9][0-9]*-rc\.[0-9][0-9]*\)$#\1#p' <<<"$remote_tags" | sort -t. -k3,3nr -k4,4nr)

if [ -n "$tag" ]; then
  note="reused - this tag already holds exactly this code"
else
  rc_last="$(sed -n "s#.*refs/tags/${next//./\\.}-rc\.\([0-9][0-9]*\)\$#\1#p" <<<"$remote_tags" | sort -n | tail -1)"
  tag="${next}-rc.$((${rc_last:--1} + 1))"
  note="new prerelease - the latest release is v0.0.${last}"
  if [ -n "$DRY_RUN" ]; then
    echo "DRY_RUN set - would tag $(git -C "$leap_cli" rev-parse --short HEAD) as $tag"
  else
    git -C "$leap_cli" -c user.name="github-actions[bot]" \
      -c user.email="github-actions[bot]@users.noreply.github.com" \
      tag -a "$tag" -m "leap-cli ${tag} for Tensorleap ${RELEASE_CANDIDATE}${DETAILS:+ (${DETAILS})}"
    git -C "$leap_cli" push origin "refs/tags/${tag}"
  fi
fi

echo "leap-cli version: ${tag} (${note})"
if [ -n "${GITHUB_OUTPUT:-}" ]; then
  echo "cli_tag=${tag}" >> "$GITHUB_OUTPUT"
  echo "note=${note}" >> "$GITHUB_OUTPUT"
fi
