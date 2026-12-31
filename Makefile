VERSION ?= $(shell git describe --tags --always 2>/dev/null || echo dev)
# Application keys for OpenSubtitles.com and TMDB (optional): with them,
# users need no key of their own. Never commit them: pass them from the
# environment.
OPENSUBTITLES_API_KEY ?=
TMDB_API_KEY ?=
LDFLAGS := -s -w -X cinearr/internal/api.Version=$(VERSION) -X cinearr/internal/update.Version=$(VERSION) -X cinearr/internal/subtitles.BuiltinOpenSubtitlesKey=$(OPENSUBTITLES_API_KEY) -X cinearr/internal/tmdb.BuiltinKey=$(TMDB_API_KEY)

.PHONY: build test lint fuzz e2e run release clean

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/cinearr ./cmd/cinearr

test:
	go vet ./...
	GOOS=windows go vet ./...
	GOOS=darwin go vet ./...
	go test ./...

# golangci-lint v2 (optional, https://golangci-lint.run), configured in .golangci.yml
lint:
	golangci-lint run ./...

# Random contents for the code that reads what others send, FUZZTIME each. The
# tests replay the usual ones; a failure is written in testdata/fuzz.
FUZZTIME ?= 1m
fuzz:
	for t in torrent:FuzzDecode dom:FuzzPage indexer:FuzzReadList indexer/cardigann:FuzzDefinition app:FuzzArchive mediainfo:FuzzCheckVideo bt:FuzzMessages bt:FuzzReadMessage bt:FuzzTorrentFile bt:FuzzCompactPeers \
		bt/mse:FuzzExchange bt/utp:FuzzPackets bt/dht:FuzzPacket cast:FuzzMessage subtitles:FuzzConvert; do \
		go test ./internal/$${t%:*} -run '^$$' -fuzz "^$${t#*:}\$$" -fuzztime $(FUZZTIME) -fuzzminimizetime 10x || exit 1; \
	done

# End-to-end tests against local fakes (Python 3 + Playwright).
e2e:
	tools/e2e/run.sh

run: build
	./bin/cinearr

# Every file of a release in dist/ (archives, Windows installer files,
# Cinearr.app): tools/release/package.sh, as the release workflow does.
# The installer itself is built with Inno Setup on Windows.
release:
	tools/release/package.sh $(patsubst v%,%,$(VERSION))

clean:
	rm -rf bin dist e2e-shots
	rm -f cmd/*/rsrc_windows_*.syso
