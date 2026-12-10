#!/usr/bin/env bash
set -euo pipefail

# Homebrew no longer publishes Intel bottles for all three tools. Install
# upstream binaries under one prefix so limactl can find its share/lima assets.
prefix=$1
mkdir -p "$prefix/bin"
downloads=$(mktemp -d "$prefix/downloads.XXXXXX")
trap 'rm -rf "$downloads"' EXIT
cd "$downloads"

fetch() {
	local url=$1 file=$2 sha256=$3
	curl --fail --silent --show-error --location --retry 3 "$url" --output "$file"
	echo "$sha256  $file" | shasum -a 256 --check
}

fetch https://github.com/abiosoft/colima/releases/download/v0.10.3/colima-Darwin-x86_64 colima \
	3082737fe8a98afda11cba7d9a20b6e56fe80c6153464beda04bec630758770b
fetch https://github.com/lima-vm/lima/releases/download/v2.2.0/lima-2.2.0-Darwin-x86_64.tar.gz lima.tar.gz \
	0d6f99c19f6e4bc3c92730c4c29d929e6927f0cb0a0ba1a84383367135a8ff31
fetch https://download.docker.com/mac/static/stable/x86_64/docker-29.7.2.tgz docker.tgz \
	fb1f1aa7ac7af4364165b9eadfda92e96c8ced508fca74f53079719891367438

tar -xzf lima.tar.gz -C "$prefix"
install -m 755 colima "$prefix/bin/colima"
tar -xzf docker.tgz docker/docker
install -m 755 docker/docker "$prefix/bin/docker"
