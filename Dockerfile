# Iglu's server image (spec §3): static binaries on a distroless base, run as
# an unprivileged user. Build it with `docker build -t iglu .` from this folder.
# docs/admin/installing.md says how to run it.

FROM node:22-bookworm-slim AS web
WORKDIR /src
COPY web/package.json web/package-lock.json web/
RUN npm --prefix web ci
COPY web web
RUN npm --prefix web run build

FROM golang:1.27.5-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/internal/webui/dist internal/webui/dist
RUN CGO_ENABLED=0 go build -trimpath -o /out/ ./cmd/iglu-server ./cmd/iglu-admin

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /out/iglu-server /out/iglu-admin /usr/local/bin/
ENTRYPOINT ["/usr/local/bin/iglu-server"]
