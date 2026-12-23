# Iglu's server image (spec §3): static binaries on a distroless base, run as
# an unprivileged user. Build it with `docker build -t iglu .` from this folder.
# docs/admin/installing.md says how to run it. For a release that also updates
# the agents and iglu-hostd, add `--build-arg IGLU_VERSION=v1.2.3 --secret
# id=release-key,src=<key>` (docs/admin/upgrading.md).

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
ARG IGLU_VERSION
RUN --mount=type=secret,id=release-key make programs IGLU_VERSION="$IGLU_VERSION" RELEASE_KEY="$(ls /run/secrets/release-key 2>/dev/null)"

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /src/bin/iglu-server /src/bin/iglu-admin /usr/local/bin/
COPY --from=build /src/bin/release /usr/local/share/iglu/release
ENTRYPOINT ["/usr/local/bin/iglu-server"]
