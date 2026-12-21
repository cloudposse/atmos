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

# Verify official release artifacts before installation or extraction.
RUN set -eu; \
    TOFU_VERSION=1.13.12; \
    KUSTOMIZE_VERSION=5.8.3; \
    case "${TARGETPLATFORM}" in \
        linux/amd64) \
            TOFU_SHA256=0a2b01f6e6acc5080d875d38725718247b8a154d3afe1a04936372dceb665722; \
            KUSTOMIZE_SHA256=cb9e31198d3f63b44848bd0afc4c8efc56e6cfef9c93a4a39a211940e6decd61 ;; \
        linux/arm64) \
            TOFU_SHA256=9b892bc87a2c0fa3b8519d050f455741da163d7d82294ad7bf6fff688f3cf950; \
            KUSTOMIZE_SHA256=9867b76482cfc6d25b546abc1d2b5a32bd137505aba640649b4b378f64f6d68f ;; \
        *) echo "Unsupported platform: ${TARGETPLATFORM}" >&2; exit 1 ;; \
    esac; \
    curl -fsSL "https://github.com/opentofu/opentofu/releases/download/v${TOFU_VERSION}/tofu_${TOFU_VERSION}_${TARGETARCH}.deb" -o /tmp/tofu.deb; \
    echo "${TOFU_SHA256}  /tmp/tofu.deb" | sha256sum -c -; \
    dpkg -i /tmp/tofu.deb; \
    curl -fsSL "https://github.com/kubernetes-sigs/kustomize/releases/download/kustomize%2Fv${KUSTOMIZE_VERSION}/kustomize_v${KUSTOMIZE_VERSION}_linux_${TARGETARCH}.tar.gz" -o /tmp/kustomize.tar.gz; \
    echo "${KUSTOMIZE_SHA256}  /tmp/kustomize.tar.gz" | sha256sum -c -; \
    tar -xzf /tmp/kustomize.tar.gz -C /usr/local/bin kustomize; \
    rm -f /tmp/tofu.deb /tmp/kustomize.tar.gz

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
