# syntax=docker/dockerfile:1

# Build a static, CGO-free binary. Generated ent/templ code and the built CSS
# are committed, so the build needs nothing but Go.
FROM golang:1.27-alpine AS build
WORKDIR /src
ENV CGO_ENABLED=0
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go build -trimpath -ldflags="-s -w" -o /out/opendx ./cmd/opendx

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/opendx /usr/local/bin/opendx
# Fly mounts the volume at /data; see fly.toml.example.
ENV OPENDX_DATABASE=/data/opendx.db OPENDX_ADDR=:8080 OPENDX_METRICS_ADDR=:9091
EXPOSE 8080 9091
ENTRYPOINT ["/usr/local/bin/opendx"]
CMD ["serve"]
