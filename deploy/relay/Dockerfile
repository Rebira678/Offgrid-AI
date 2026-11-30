# The Offgrid hub (relay) as a container. Build from the repository root:
#   docker build -f deploy/relay/Dockerfile -t offgrid-relay .
# Run (one folder holds everything; back it up):
#   docker run -d --name relay --restart unless-stopped -p 8443:8443 -v offgrid-relay:/data offgrid-relay
#   docker logs relay                      # prints the hub's DEVICE ID: give it to the sites as -peer-device
#   docker exec relay offgrid hub group add ...   (see: offgrid hub help)
# The hub reads and relays signed ops; it cannot forge them (ADR 013). It speaks mutual TLS on 8443.

FROM golang:1.24-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# cgo is on because the database driver is SQLite's C library.
RUN CGO_ENABLED=1 go build -trimpath -ldflags "-s -w" -o /out/offgrid ./cmd/offgrid

FROM debian:bookworm-slim
RUN useradd --system --uid 10001 --home-dir /data --shell /usr/sbin/nologin offgrid \
 && mkdir /data && chown offgrid:offgrid /data && chmod 700 /data
COPY --from=build /out/offgrid /usr/local/bin/offgrid
COPY deploy/relay/entrypoint.sh /usr/local/bin/entrypoint.sh
USER offgrid
ENV OFFGRID_IDENTITY_KEY=/data/device.key
VOLUME /data
EXPOSE 8443
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s CMD ["offgrid", "hub", "group", "list", "-dir", "/data"]
ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
CMD ["offgrid", "hub", "serve", "-dir", "/data", "-addr", "0.0.0.0:8443"]
