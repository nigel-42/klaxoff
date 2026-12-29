VERSION ?= $(shell scripts/version.sh version)
COMMIT ?= $(shell scripts/version.sh commit)
BUILD_TIME ?= $(shell scripts/version.sh build-time)
LDFLAGS := -s -w -X github.com/nigel-42/klaxoff/internal/version.Version=$(VERSION) -X github.com/nigel-42/klaxoff/internal/version.Commit=$(COMMIT) -X github.com/nigel-42/klaxoff/internal/version.BuildTime=$(BUILD_TIME)

.PHONY: test build image local-build

test:
	docker build --target test .

build:
	docker build --target build --output type=local,dest=./bin \
		--build-arg VERSION=$(VERSION) \
		--build-arg COMMIT=$(COMMIT) \
		--build-arg BUILD_TIME=$(BUILD_TIME) \
		.

image:
	docker build -t klaxoff:local \
		--build-arg VERSION=$(VERSION) \
		--build-arg COMMIT=$(COMMIT) \
		--build-arg BUILD_TIME=$(BUILD_TIME) \
		.

local-build:
	CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o bin/klaxoff ./cmd/klaxoff
