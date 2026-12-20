# One image for the whole suite: the agent, the store with every package
# this repository offers, and the edge manager. docker-compose.yml runs it
# three ways.
#
#   docker build -t iot-suite .

FROM golang:1.24-alpine AS build
ENV CGO_ENABLED=0 GOTOOLCHAIN=local GOFLAGS=-trimpath
WORKDIR /src
COPY . .
# Builds the agent, every plugin driver and app, and packs them together
# with the device packages into a store folder.
#
# Behind a proxy that re-signs HTTPS, pass its certificate as a build secret
# (docs/docker.md); without one this is an ordinary build.
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    --mount=type=secret,id=extra_ca,target=/etc/ssl/certs/extra-ca.crt,required=false \
    sh scripts/build-store.sh /out/store \
 && cp iot_engine/iot_engine /out/iot_engine \
 && (cd apps && go build -o /out/edge-manager ./edge-manager)

FROM alpine:3.20
# Nothing is installed from the network here: certificates and time zones
# come from the build stage.
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /usr/local/go/lib/time/zoneinfo.zip /usr/local/share/zoneinfo.zip
ENV ZONEINFO=/usr/local/share/zoneinfo.zip

RUN adduser -D -u 10001 -h /data iot \
 && mkdir -p /site /data/drivers /data/apps \
 && chown -R iot:iot /site /data

COPY --from=build /out/iot_engine /out/edge-manager /usr/local/bin/
# The store rewrites its index when it starts, so it owns its folder.
COPY --from=build --chown=iot:iot /out/store /opt/iot/store
COPY examples /opt/iot/examples
COPY docker/entrypoint.sh /usr/local/bin/iot-entrypoint
RUN chmod 755 /usr/local/bin/iot-entrypoint

USER iot
WORKDIR /data
VOLUME ["/site", "/data"]
ENTRYPOINT ["iot-entrypoint"]
CMD ["agent"]
