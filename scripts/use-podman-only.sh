#!/usr/bin/env bash
#
# Turn a GitHub-hosted Ubuntu runner into a Podman-only host, the way a
# customer without Docker has it: Docker's daemon stopped, no `docker` command,
# no podman-docker, and rootful Podman's API socket running.
#
# The installer must then find Podman by itself, give the tensorleap group its
# socket, and never call a `docker` command.
#
# Usage (needs passwordless sudo): scripts/use-podman-only.sh
set -euo pipefail

sudo systemctl disable --now docker.socket docker.service 2>/dev/null || true
for bin in /usr/bin/docker /usr/local/bin/docker; do
  if [ -e "$bin" ]; then sudo mv "$bin" "$bin.disabled"; fi
done
hash -r
if command -v docker >/dev/null; then
  echo "❌ a docker command is still on PATH: $(command -v docker)"
  exit 1
fi

sudo apt-get update -q
sudo apt-get install -y -q podman
sudo apt-get remove -y -q podman-docker 2>/dev/null || true

major=$(podman version --format '{{.Client.Version}}' | cut -d. -f1)
if [ "$major" -lt 4 ]; then
  echo "❌ Podman $(podman version --format '{{.Client.Version}}') is too old; Tensorleap needs Podman 4+"
  exit 1
fi

sudo systemctl enable --now podman.socket
sudo podman version
echo "✅ Podman-only host: no docker command, podman.socket running"
