# Use the published Linux binary for the target architecture.
FROM ghcr.io/cloudposse/atmos:1.235.1@sha256:f82c87a1bb7662f6976a2a5575a5a3a013778734cf4d2177c89cd7226b04fcaa AS atmos

FROM ghcr.io/runatlantis/atlantis:v0.37.1
COPY --from=atmos /usr/local/bin/atmos /usr/local/bin/atmos
RUN ATMOS_CHECK_FOR_UPDATES=false ATMOS_TELEMETRY_ENABLED=false /usr/local/bin/atmos version --format json | grep -Eq '"version"[[:space:]]*:[[:space:]]*"v?1\.235\.1"'
COPY repos.yaml /repos.yaml
