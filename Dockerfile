# syntax=docker/dockerfile:1
# Image of Cinearr in server mode (see docs/guide.md#docker and
# deploy/docker/compose.yaml).
#
#   docker build --build-arg VERSION=0.8.0 -t cinearr .
#
# The application keys of OpenSubtitles.com and TMDB, when given, come from
# BuildKit secrets (never build arguments, which stay in the history):
#   docker build --secret id=OPENSUBTITLES_API_KEY,env=OPENSUBTITLES_API_KEY \
#                --secret id=TMDB_API_KEY,env=TMDB_API_KEY .

# The toolchain of the releases (actions/setup-go with "stable"); go.mod
# gives the least version.
ARG GO_VERSION=1

FROM --platform=$BUILDPLATFORM golang:${GO_VERSION}-alpine AS build
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
ARG REPO=Garmubu/cinearr
WORKDIR /src
# the modules, downloaded again only when they change
COPY go.mod go.sum* ./
RUN go mod download
COPY . .
# Go builds for the target system itself: no emulation for arm64. The
# flags are those of tools/release/package.sh.
RUN --mount=type=secret,id=OPENSUBTITLES_API_KEY,required=false \
    --mount=type=secret,id=TMDB_API_KEY,required=false \
    --mount=type=cache,target=/root/.cache/go-build \
    os_key="$(cat /run/secrets/OPENSUBTITLES_API_KEY 2>/dev/null || true)" && \
    tmdb_key="$(cat /run/secrets/TMDB_API_KEY 2>/dev/null || true)" && \
    CGO_ENABLED=0 GOOS="$TARGETOS" GOARCH="$TARGETARCH" go build -trimpath \
      -ldflags "-s -w -X cinearr/internal/api.Version=${VERSION} -X cinearr/internal/update.Version=${VERSION} -X cinearr/internal/update.Repo=${REPO} -X cinearr/internal/subtitles.BuiltinOpenSubtitlesKey=${os_key} -X cinearr/internal/tmdb.BuiltinKey=${tmdb_key}" \
      -o /out/cinearr ./cmd/cinearr && \
    mkdir -p /out/config /out/licenses && \
    go run ./tools/licenses -systems linux > /out/licenses/THIRD-PARTY-LICENSES.txt && \
    cp LICENSE /out/licenses/

# distroless: no shell, no package manager; CA certificates and time zones
# included, user nonroot (65532) unless compose sets another.
FROM gcr.io/distroless/static-debian12:nonroot
ARG VERSION=dev
ARG REVISION=
LABEL org.opencontainers.image.title="Cinearr" \
      org.opencontainers.image.description="Films and series: torrent sites, torrent client, library and subtitles in one application" \
      org.opencontainers.image.source="https://github.com/Garmubu/cinearr" \
      org.opencontainers.image.url="https://github.com/Garmubu/cinearr" \
      org.opencontainers.image.documentation="https://github.com/Garmubu/cinearr/blob/main/docs/guide.md#docker" \
      org.opencontainers.image.licenses="GPL-3.0" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${REVISION}"
COPY --from=build /out/cinearr /usr/local/bin/cinearr
COPY --from=build /out/licenses /usr/share/licenses/cinearr
# a volume created by Docker takes the owner of this folder
COPY --from=build --chown=65532:65532 /out/config /config
# server mode: login, no player, updates by a new image
ENV CINEARR_SERVER=1 CINEARR_DATA=/config
VOLUME /config
# interface; incoming connections of the integrated torrent client
EXPOSE 7979 51420/tcp 51420/udp
USER nonroot
HEALTHCHECK --interval=30s --timeout=10s --start-period=20s --retries=3 CMD ["/usr/local/bin/cinearr", "-healthcheck"]
ENTRYPOINT ["/usr/local/bin/cinearr"]
CMD ["-no-window", "-listen", "0.0.0.0:7979", "-data", "/config"]
