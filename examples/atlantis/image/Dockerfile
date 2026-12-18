# Use the Linux binary for the target architecture from the stable release.
FROM ghcr.io/cloudposse/atmos:1.236.0 AS atmos

FROM ghcr.io/runatlantis/atlantis:v0.37.1
COPY --from=atmos /usr/local/bin/atmos /usr/local/bin/atmos
RUN info="$(ATMOS_TELEMETRY_ENABLED=false /usr/local/bin/atmos version --format json --check=false)" \
    && printf '%s\n' "$info" | grep -Eq '"version"[[:space:]]*:[[:space:]]*"v?1\.236\.0"' \
    && printf '%s\n' "$info" | grep -Eq '"ci\.atlantis"[[:space:]]*:[[:space:]]*true'
COPY repos.yaml /repos.yaml
