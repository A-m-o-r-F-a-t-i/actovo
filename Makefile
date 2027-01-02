.PHONY: fmt fmt-check test test-scripts test-scripts-macos vet race build check run docker-build docker-dev-build docker-browser-build docker-up docker-browser-up docker-down smoke-docker logs clean clean-local-artifacts install install-linux install-macos uninstall-macos test-install-macos deploy-macos-source restart-macos

APP := actovo
IMAGE := actovo:local
DEV_IMAGE := actovo:dev
BROWSER_IMAGE := actovo:browser
HOST ?= 127.0.0.1
PORT ?= 8765
LOG_LEVEL ?= info
BUILD_COMMIT ?= $(shell git rev-parse HEAD 2>/dev/null || printf unknown)
BUILD_DATE ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
BUILD_LDFLAGS := -X github.com/A-m-o-r-F-a-t-i/actovo/internal/buildinfo.Commit=$(BUILD_COMMIT) -X github.com/A-m-o-r-F-a-t-i/actovo/internal/buildinfo.BuildDate=$(BUILD_DATE)
DOCKER_BUILD_ARGS := --build-arg BUILD_COMMIT=$(BUILD_COMMIT) --build-arg BUILD_DATE=$(BUILD_DATE)

fmt:
	gofmt -w ./cmd ./internal ./desktop

fmt-check:
	@files="$$(gofmt -l ./cmd ./internal ./desktop)"; \
	if [ -n "$$files" ]; then \
		printf 'unformatted Go files:\n%s\n' "$$files"; \
		exit 1; \
	fi

test:
	go test ./...

test-scripts:
	./scripts/test/check-scripts.sh
	go test ./scripts/test -run TestScriptGovernance -count=1

test-scripts-macos:
	./scripts/test/check-scripts.sh --macos

vet:
	go vet ./...

race:
	go test -race ./...

build:
	go build -trimpath -ldflags "$(BUILD_LDFLAGS)" -o ./bin/$(APP) ./cmd/actovo

check: fmt-check test test-scripts vet build

run:
	go run ./cmd/actovo --host $(HOST) --port $(PORT) --log-level $(LOG_LEVEL)

install:
	./scripts/install/install.sh

install-linux:
	./scripts/install/install.sh

install-macos:
	./scripts/install/install.sh

uninstall-macos:
	./scripts/install/install.sh --uninstall

test-install-macos:
	./scripts/test/test-install-macos.sh

docker-build:
	docker build $(DOCKER_BUILD_ARGS) --target runtime -t $(IMAGE) .

docker-dev-build:
	docker build $(DOCKER_BUILD_ARGS) --target dev -t $(DEV_IMAGE) .

docker-browser-build:
	docker build $(DOCKER_BUILD_ARGS) --target browser -t $(BROWSER_IMAGE) .

docker-up:
	ACTOVO_IMAGE=$(IMAGE) docker compose up -d

docker-browser-up:
	ACTOVO_IMAGE=$(BROWSER_IMAGE) ACTOVO_BROWSER_ENABLED=true docker compose up -d

docker-down:
	docker compose down

smoke-docker:
	./packaging/docker/smoke-docker.sh

logs:
	docker compose logs -f

clean:
	rm -rf ./bin

clean-local-artifacts:
	@printf 'cleaning ignored local ACTOVO artifacts\n'
	@rm -f ./actovo.new ./actovo.new.* ./actovo.prev ./actovo.prev.* ./actovo.bak* ./actovo.killed*
	@rm -rf ./bin ./coverage.out
