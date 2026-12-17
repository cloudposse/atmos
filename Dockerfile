# Cross-compile on the builder so both platforms use the same patched Go
# standard library. Upstream release binaries embed older dependencies.
FROM --platform=$BUILDPLATFORM golang:1.27.5-trixie@sha256:0927a69e8e51ee2a7c8a9eebd81faf0dc9b363f3192a7e84f8c9b41635565f3c AS tools
ENV GOTOOLCHAIN=local CGO_ENABLED=0
WORKDIR /src
# Keep the upstream local go-getter replacement from the full source tree.
ADD --checksum=sha256:6e1de150ebe03deebaeeffbe8cf6250fa974c1701781f375f113ff59f8e76120 https://codeload.github.com/opentofu/opentofu/tar.gz/refs/tags/v1.12.14 /tmp/tofu.tar.gz
RUN tar -xzf /tmp/tofu.tar.gz --strip-components=1 && \
    go get github.com/go-jose/go-jose/v4@v4.1.6 github.com/klauspost/compress@v1.20.2 \
        golang.org/x/net@v0.64.0 google.golang.org/grpc@v1.83.2 oras.land/oras-go/v2@v2.6.2
ARG TARGETARCH
RUN GOOS=linux GOARCH="$TARGETARCH" go build -mod=mod -trimpath \
    -ldflags="-s -w -X github.com/opentofu/opentofu/version.dev=no" -o /out/tofu ./cmd/tofu
# Go verifies the pinned module and its dependencies via the checksum database.
WORKDIR /kustomize
RUN GOOS=linux GOARCH="$TARGETARCH" go install -trimpath -ldflags="-s -w" sigs.k8s.io/kustomize/kustomize/v5@v5.8.3 && \
    # Go places cross-compiled binaries in a platform subdirectory.
    bin=/go/bin && \
    if [ "$TARGETARCH" != "$(go env GOARCH)" ]; then bin="$bin/linux_${TARGETARCH}"; fi && \
    mv "$bin/kustomize" /out/kustomize

# Use a target-platform base image.
# trixie (glibc 2.41) is required so PyInstaller-bundled tools installed via the
# Atmos toolchain — notably Checkov, which needs GLIBC_2.38+ — can load their
# frozen Python runtime. bookworm (glibc 2.36) fails with a missing-version error.
FROM debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0

# Define the arguments for the Atmos version and target platform.
ARG TARGETPLATFORM
ARG ATMOS_VERSION
ARG TARGETARCH
ARG TARGETOS

# Fail the build if the base userland does not match the build target, so a
# future platform override cannot silently publish a wrong-architecture image.
RUN a="$(dpkg --print-architecture)"; [ "$a" = "$TARGETARCH" ] || { \
      echo "FATAL: base userland is $a but build target is $TARGETOS/$TARGETARCH" >&2; exit 1; }

# Check if ATMOS_VERSION is set
RUN if [ -z "$ATMOS_VERSION" ]; then echo "ERROR: ATMOS_VERSION argument must be set" && exit 1; fi

# Set SHELL to use bash and enable pipefail
SHELL ["/bin/bash", "-eo", "pipefail", "-c"]

RUN set -ex; \
    echo 'APT::Install-Recommends "false";' > /etc/apt/apt.conf.d/99-no-recommends; \
    # Update the package list
    apt-get update; \
    # Apply security updates to packages inherited from the pinned base.
    DEBIAN_FRONTEND=noninteractive apt-get -y upgrade; \
    # Install runtime dependencies required by Atmos-managed tools.
    apt-get -y install  --no-install-recommends curl git gnupg ca-certificates docker.io docker-cli python3; \
    # Install the Cloud Posse Debian repository (inlined from cfg/setup/bash.deb.sh
    # instead of piping a downloaded script into bash, per Scorecard Pinned-Dependencies).
    curl -1sLf 'https://dl.cloudsmith.io/public/cloudposse/packages/gpg.7333C6FDEFA717CC.key' | gpg --dearmor -o /usr/share/keyrings/cloudposse-packages-archive-keyring.gpg; \
    chmod 644 /usr/share/keyrings/cloudposse-packages-archive-keyring.gpg; \
    . /etc/os-release; \
    curl -1sLf "https://dl.cloudsmith.io/public/cloudposse/packages/config.deb.txt?distro=debian&codename=${VERSION_CODENAME}" -o /etc/apt/sources.list.d/cloudposse-packages.list; \
    chmod 644 /etc/apt/sources.list.d/cloudposse-packages.list; \
    # Refresh the package index after adding Cloudsmith.
    apt-get update; \
    # Install toolchain used with Atmos \
    apt-get -y install --no-install-recommends terraform kubectl helmfile helm; \
    # Install the helm-diff plugin required by Helmfile.
    # Helm 4 requires --verify=false because helm-diff does not ship .prov signature files.
    helm plugin install --verify=false https://github.com/databus23/helm-diff; \
    # Clean up the package lists to keep the image clean
    rm -rf /var/lib/apt/lists/*

COPY --from=tools /src/LICENSE /usr/share/doc/tofu/copyright
COPY --from=tools /out/tofu /usr/bin/tofu
COPY --from=tools /out/kustomize /usr/local/bin/kustomize

# Strip setuid/setgid bits from binaries Atmos never uses (user/password
# management: su, passwd, chsh, chage, chfn, expiry, gpasswd, newgrp,
# unix_chkpwd; filesystem: mount, umount) — all shipped by the base Debian
# image, none installed or needed by Atmos itself. Doesn't change current
# behavior (everything in this image already runs as root by default), but
# removes a local privilege-escalation vector for anyone who runs this image,
# or a derived image, as a non-root user.
RUN find / -xdev -perm /6000 -type f -exec chmod a-s {} \;

# Install Atmos from the GitHub Release
RUN case ${TARGETPLATFORM} in \
        "linux/amd64") OS=linux; ARCH=amd64 ;; \
        "linux/arm64") OS=linux; ARCH=arm64 ;; \
        *) echo "Unsupported platform: ${TARGETPLATFORM}" && exit 1 ;; \
    esac && \
    echo "Downloading Atmos v${ATMOS_VERSION#v} for ${OS}/${ARCH}" && \
    curl -1sSLf "https://github.com/cloudposse/atmos/releases/download/v${ATMOS_VERSION#v}/atmos_${ATMOS_VERSION#v}_${OS}_${ARCH}" -o /usr/local/bin/atmos && \
    chmod +x /usr/local/bin/atmos

# Confirms the atmos binary itself is present and runnable; this image has no
# long-running daemon to probe.
HEALTHCHECK CMD ["atmos", "version"]
