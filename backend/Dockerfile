FROM golang:1.24-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /flowdev ./cmd/server && \
    CGO_ENABLED=0 go build -trimpath -o /flowdev-notify ./cmd/notify-ops

FROM alpine:3.22
# Fixed IDs match Dockerfile.backup on the shared read-only image volume.
RUN addgroup -S -g 101 flowdev && adduser -S -u 100 -G flowdev flowdev && mkdir -p /data/images && chown flowdev:flowdev /data/images
USER flowdev
COPY --from=build /flowdev /usr/local/bin/flowdev
COPY --from=build /flowdev-notify /usr/local/bin/flowdev-notify
EXPOSE 8080
ENTRYPOINT ["flowdev"]
