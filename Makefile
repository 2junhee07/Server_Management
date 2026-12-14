VERSION ?= $(shell git describe --always --dirty)
MODULE  = github.com/2junhee07/Server_Management
LDFLAGS = -s -w -X $(MODULE)/internal/version.Version=$(VERSION)
HUB_ARCH ?= amd64

.PHONY: agents hub test run

agents:
	for a in amd64 arm64; do \
		CGO_ENABLED=0 GOOS=linux GOARCH=$$a go build -ldflags "$(LDFLAGS)" -o internal/agentbin/bin/server-hub-agent-linux-$$a ./cmd/agent || exit 1; \
	done
	printf '%s' '$(VERSION)' > internal/agentbin/bin/VERSION

hub: agents
	CGO_ENABLED=0 GOOS=linux GOARCH=$(HUB_ARCH) go build -ldflags "$(LDFLAGS)" -o dist/server-hub-linux-$(HUB_ARCH) ./cmd/hub

test:
	go test ./...
	if [ -n "$$(find internal/web/static/js -maxdepth 1 -name '*.test.mjs' 2>/dev/null)" ]; then node --test internal/web/static/js/*.test.mjs; fi

run: agents
	go run ./cmd/hub -data ./.data -listen :8443
