#!/usr/bin/env bash
#
# Check a published leap-cli release the way a user gets it: download the
# binary for this machine from the GitHub release and ask it what it is.
#
#   - it reports the released version (`leap version -o json`, cli)
#   - it ships the skills tag the release pinned (skillsRef), and
#     tensorleap/skills has that tag: `leap mcp config` installs it, so a CLI
#     without it leaves new setups with no skills
#   - a release candidate's CLI (v0.0.N-rc.M) is a prerelease and is not the
#     latest release, which install.sh and `leap cli upgrade` hand to everyone;
#     a production CLI is not a prerelease
#
# Usage (GH_TOKEN must read tensorleap/leap-cli; needs gh, git and jq):
#   scripts/check-cli-release.sh v0.0.170 skills-v2
#   scripts/check-cli-release.sh v0.0.170-rc.1 skills-v2-rc.1
#
# With no skills tag (a leap-cli branch from before skills were pinned) only the
# release itself is checked.

set -euo pipefail
# shellcheck source-path=SCRIPTDIR source=lib/release-common.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/release-common.sh"

REPO="tensorleap/leap-cli"
SKILLS_REPO="https://github.com/tensorleap/skills.git"

tag="${1:-}"
skills_ref="${2:-}"
[ -n "$tag" ] || die "usage: $0 <leap-cli tag> [<skills tag it ships>]"

case "$(uname -s)" in
  Linux) os=linux ;;
  Darwin) os=darwin ;;
  *) die "no leap binary to check on $(uname -s)" ;;
esac
case "$(uname -m)" in
  x86_64 | amd64) arch=amd64 ;;
  aarch64 | arm64) arch=arm64 ;;
  *) die "no leap binary to check on $(uname -m)" ;;
esac
asset="leap-${os}-${arch}"

prerelease="$(gh release view "$tag" --repo "$REPO" --json isPrerelease --jq .isPrerelease)" \
  || die "leap-cli ${tag} is not released"
if [[ "$tag" == *-rc.* ]]; then
  [ "$prerelease" = true ] \
    || die "${tag} is the CLI of a release candidate but was published as a normal release, so install.sh hands it to everyone. Mark it now: gh release edit ${tag} --repo ${REPO} --prerelease"
  latest="$(gh api "repos/${REPO}/releases/latest" --jq .tag_name)" \
    || die "cannot read the latest release of ${REPO}"
  [ "$latest" != "$tag" ] \
    || die "${tag} is the CLI of a release candidate but is the latest release, so install.sh hands it to everyone"
  echo "✅ ${tag} is a prerelease; the latest release stays ${latest}"
else
  [ "$prerelease" = false ] \
    || die "${tag} was published as a prerelease, so install.sh does not hand it out. Fix it: gh release edit ${tag} --repo ${REPO} --prerelease=false --latest"
  echo "✅ ${tag} is a normal release"
fi

if [ -z "$skills_ref" ]; then
  echo "No skills tag to check: this leap-cli predates pinned skills"
  exit 0
fi

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
gh release download "$tag" --repo "$REPO" --pattern "$asset" --dir "$work" \
  || die "cannot download ${asset} from release ${tag}"
chmod +x "$work/$asset"

# An empty HOME: the binary answers for itself, not for a CLI config or a
# signed-in server this machine happens to have.
info="$(HOME="$work" "$work/$asset" version -o json)" \
  || die "the released ${asset} of ${tag} cannot run \`leap version -o json\`"
cli="$(jq -r '.cli // empty' <<<"$info")"
shipped="$(jq -r '.skillsRef // empty' <<<"$info")"
[ "$cli" = "$tag" ] \
  || die "the released ${asset} of ${tag} reports version '${cli}'"
[ -n "$shipped" ] \
  || die "the released ${asset} of ${tag} ships no skills tag (skillsRef is empty)"
[ "$shipped" = "$skills_ref" ] \
  || die "the released ${asset} of ${tag} ships skills '${shipped}', not '${skills_ref}' as this release pinned"
git ls-remote --exit-code --tags "$SKILLS_REPO" "refs/tags/${shipped}" >/dev/null \
  || die "${tag} ships skills '${shipped}', but tensorleap/skills has no such tag: \`leap mcp config\` would install nothing"

echo "✅ ${tag} (${asset}) ships skills ${shipped}, and tensorleap/skills has that tag"
