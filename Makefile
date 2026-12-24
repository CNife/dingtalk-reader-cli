VERSION ?= $(shell git describe --tags --always --dirty | sed 's/^v//')
COMMIT ?= $(shell git rev-parse --short=7 HEAD)
DATE ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -s -w -X main.version=$(VERSION) -X main.commit=$(COMMIT) -X main.date=$(DATE)
BIN ?= dingtalk-reader
GOPATH_DIR := $(firstword $(subst :, ,$(shell go env GOPATH)))

.PHONY: build install test lint snapshot skill skill-check

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/dingtalk-reader

install:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o "$(GOPATH_DIR)/bin/dingtalk-reader" ./cmd/dingtalk-reader

test:
	go test ./...

skill:
	UPDATE_SKILL=1 go test ./cmd/dingtalk-reader -run TestSkillDoc

skill-check:
	go test ./cmd/dingtalk-reader -run TestSkillDoc

lint:
	go vet ./...

snapshot:
	goreleaser release --snapshot --clean
