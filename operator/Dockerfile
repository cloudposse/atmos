# Build context contains same-revision Linux binaries named atmos and atmos-operator.
FROM ghcr.io/cloudposse/atmos:1.235.0
ARG TARGETARCH
COPY ${TARGETARCH}/atmos ${TARGETARCH}/atmos-operator /usr/local/bin/
ENTRYPOINT ["atmos-operator"]
CMD ["serve"]
