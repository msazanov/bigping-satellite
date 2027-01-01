# Build from the release directory created by docker-context.sh.
FROM scratch
ARG TARGETARCH
ARG TARGETVARIANT
COPY ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --chown=65532:65532 state/ /state/
COPY satellite-linux-${TARGETARCH}${TARGETVARIANT} /satellite
USER 65532:65532
ENTRYPOINT ["/satellite", "-state", "/state/identity"]
CMD ["run"]
