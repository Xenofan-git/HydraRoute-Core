FROM debian:13-slim
ARG REVISION
ARG VERSION
LABEL org.opencontainers.image.title="HydraRoute Core" \
      org.opencontainers.image.source="https://github.com/Xenofan-git/HydraRoute-Core" \
      org.opencontainers.image.revision=$REVISION \
      org.opencontainers.image.version=$VERSION
RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates curl iproute2 iputils-ping openssl util-linux \
    && rm -rf /var/lib/apt/lists/* \
    && groupadd --gid 10001 hydraroute \
    && useradd --uid 10001 --gid 10001 --no-create-home --home-dir /var/lib/hydraroute --shell /usr/sbin/nologin hydraroute \
    && install -d -m 0700 -o 10001 -g 10001 /var/lib/hydraroute /var/lib/hydraroute/config /var/lib/hydraroute/state /var/lib/hydraroute/state/geo-assets
COPY --chmod=0755 bundle/hrapi bundle/xray /usr/local/libexec/hydraroute/
COPY bundle/Xray-LICENSE.txt bundle/Xray-BUILD-MANIFEST.txt bundle/xray-source-4e91203.tar.gz /usr/share/doc/hydraroute/
COPY --chmod=0755 entrypoint.sh /usr/local/bin/hrcore-container
ENV XRAY_LOCATION_ASSET=/var/lib/hydraroute/state/geo-assets \
    HOME=/var/lib/hydraroute
WORKDIR /usr/local/libexec/hydraroute
USER 10001:10001
EXPOSE 17890/tcp
STOPSIGNAL SIGTERM
HEALTHCHECK --interval=15s --timeout=5s --start-period=45s --retries=4 CMD curl --noproxy '*' -fsS --max-time 4 http://127.0.0.1:17890/healthz >/dev/null || exit 1
ENTRYPOINT ["/usr/local/bin/hrcore-container"]
CMD ["run"]
