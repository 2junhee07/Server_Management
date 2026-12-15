DAY := $(or $(shell git log -1 --format=%cd --date=format-local:%Y%m%d 2>/dev/null),dev)
NTH := $(shell git log --format=%cd --date=format-local:%Y%m%d 2>/dev/null | grep -cx '$(DAY)')
VERSION := $(or $(VERSION),0.1.0_$(DAY)$(if $(filter-out 0 1,$(NTH)),-$(shell expr $(NTH) - 1)))
MODULE  = github.com/2junhee07/Server_Management
LDFLAGS = -s -w -X $(MODULE)/internal/version.Version=$(VERSION)
HUB_ARCH ?= amd64

.PHONY: agents hub test run deploy install-unit check-host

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

check-host:
	$(if $(HOST),,$(error HOST=<hub LXC 주소>를 지정하세요))

deploy: check-host hub
	scp dist/server-hub-linux-$(HUB_ARCH) root@$(HOST):/usr/local/bin/server-hub.new
	ssh root@$(HOST) 'mv /usr/local/bin/server-hub.new /usr/local/bin/server-hub && systemctl restart server-hub'

install-unit: check-host
	scp deploy/server-hub.service root@$(HOST):/etc/systemd/system/server-hub.service
	ssh root@$(HOST) 'systemctl daemon-reload && systemctl enable --now server-hub'
