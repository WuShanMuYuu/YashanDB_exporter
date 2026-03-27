ARCH           ?= $(shell uname -m)
OS_TYPE        ?= $(shell uname -s | tr '[:upper:]' '[:lower:]')
ARCH_TYPE      ?= $(subst x86_64,amd64,$(patsubst i%86,386,$(ARCH)))
GOOS           ?= $(shell go env GOOS)
GOARCH         ?= $(shell go env GOARCH)
VERSION        ?= 0.1.0
LDFLAGS        := -X main.Version=$(VERSION)
GOFLAGS        := -ldflags "$(LDFLAGS) -s -w"
BUILD_ARGS      = --build-arg VERSION=$(VERSION)
OUTDIR          = ./dist
LINTER_VERSION ?= v1.55.2
LINTER_IMAGE   ?= docker.io/golangci/golangci-lint:$(LINTER_VERSION)

ifeq ($(shell command -v podman 2> /dev/null),)
    DOCKER_CMD  = docker
else
    DOCKER_CMD  = podman
endif

IMAGE_NAME     ?= yashan-technologies/yashandb_exporter
IMAGE_ID       ?= $(IMAGE_NAME):$(VERSION)
IMAGE_ID_LATEST?= $(IMAGE_NAME):latest
RELEASE        ?= true

UBUNTU_BASE_IMAGE       ?= docker.io/library/ubuntu:24.04
ALPINE_BASE_IMAGE       ?= docker.io/library/alpine:3.19
SCRATCH_BASE_IMAGE      ?= scratch

ifeq ($(GOOS), windows)
EXT?=.exe
else
EXT?=
endif

export LD_LIBRARY_PATH

version:
	@echo "$(VERSION)"

.PHONY: go-build
go-build:
	@echo "Build $(OS_TYPE)"
	mkdir -p $(OUTDIR)/yashandb_exporter-$(VERSION).$(GOOS)-$(GOARCH)/
	go build $(GOFLAGS) -o $(OUTDIR)/yashandb_exporter-$(VERSION).$(GOOS)-$(GOARCH)/yashandb_exporter$(EXT)
	cp default-metrics.toml $(OUTDIR)/yashandb_exporter-$(VERSION).$(GOOS)-$(GOARCH)/
	(cd dist ; tar cfz yashandb_exporter-$(VERSION).$(GOOS)-$(GOARCH).tar.gz yashandb_exporter-$(VERSION).$(GOOS)-$(GOARCH))

.PHONY: go-build-linux-amd64
go-build-linux-amd64:
	GOOS=linux GOARCH=amd64 $(MAKE) go-build -j2

.PHONY: go-build-linux-arm64
go-build-linux-arm64:
	GOOS=linux GOARCH=arm64 $(MAKE) go-build -j2

.PHONY: go-build-darwin-amd64
go-build-darwin-amd64:
	GOOS=darwin GOARCH=amd64 $(MAKE) go-build -j2

.PHONY: go-build-darwin-arm64
go-build-darwin-arm64:
	GOOS=darwin GOARCH=arm64 $(MAKE) go-build -j2

.PHONY: go-build-windows-amd64
go-build-windows-amd64:
	GOOS=windows GOARCH=amd64 $(MAKE) go-build -j2

go-lint:
	@echo "Linting codebase"
	mkdir -p ~/.cache/golangci-lint/$(LINTER_VERSION)
	$(DOCKER_CMD) run --rm -v $$PWD:/app -v ~/.cache/golangci-lint/$(LINTER_VERSION):/root/.cache -w /app \
	                $(LINTER_IMAGE) golangci-lint run -v

local-build: go-build
	@true

build: docker
	@true

deps:
	go mod tidy
	go mod download

go-test:
	@echo "Run tests"
	GOOS=$(OS_TYPE) GOARCH=$(ARCH_TYPE) go test -coverprofile="test-coverage.out" $$(go list ./... | grep -v /vendor/)

clean:
	rm -rf ./dist

docker: ubuntu-image alpine-image scratch-image

push-images:
	@make --no-print-directory push-ubuntu-image
	@make --no-print-directory push-alpine-image

ubuntu-image:
	if DOCKER_CLI_EXPERIMENTAL=enabled $(DOCKER_CMD) manifest inspect "$(IMAGE_ID)" > /dev/null; then \
		echo "Image \"$(IMAGE_ID)\" already exists"; \
	else \
		$(DOCKER_CMD) build --progress=plain $(BUILD_ARGS) --build-arg BASE_IMAGE=$(UBUNTU_BASE_IMAGE) -t "$(IMAGE_ID)" . && \
		$(DOCKER_CMD) tag "$(IMAGE_ID)" "$(IMAGE_ID_LATEST)"; \
	fi

push-ubuntu-image:
	$(DOCKER_CMD) push $(IMAGE_ID)
ifeq ("$(RELEASE)", "true")
	$(DOCKER_CMD) push "$(IMAGE_ID_LATEST)"
endif

sign-ubuntu-image:
ifneq ("$(wildcard cosign.key)",)
	cosign sign --key cosign.key $(IMAGE_ID)
	cosign sign --key cosign.key $(IMAGE_ID_LATEST)
else
	@echo "Can't find cosign.key file"
endif

alpine-image:
	if DOCKER_CLI_EXPERIMENTAL=enabled $(DOCKER_CMD) manifest inspect "$(IMAGE_ID)-alpine" > /dev/null; then \
		echo "Image \"$(IMAGE_ID)-alpine\" already exists"; \
	else \
		$(DOCKER_CMD) build --progress=plain $(BUILD_ARGS) -t "$(IMAGE_ID)-alpine" --build-arg BASE_IMAGE=$(ALPINE_BASE_IMAGE) . && \
		$(DOCKER_CMD) tag "$(IMAGE_ID)-alpine" "$(IMAGE_NAME):alpine"; \
	fi

push-alpine-image:
	$(DOCKER_CMD) push $(IMAGE_ID)-alpine
ifeq ("$(RELEASE)", "true")
	$(DOCKER_CMD) push "$(IMAGE_NAME):alpine"
endif

sign-alpine-image:
ifneq ("$(wildcard cosign.key)",)
	cosign sign --key cosign.key $(IMAGE_ID)-alpine
else
	@echo "Can't find cosign.key file"
endif

scratch-image:
	if DOCKER_CLI_EXPERIMENTAL=enabled $(DOCKER_CMD) manifest inspect "$(IMAGE_ID)-scratch" > /dev/null; then \
		echo "Image \"$(IMAGE_ID)-scratch\" already exists"; \
	else \
		$(DOCKER_CMD) build --progress=plain $(BUILD_ARGS) -t "$(IMAGE_ID)-scratch" --build-arg BASE_IMAGE=$(SCRATCH_BASE_IMAGE) --build-arg CGO_ENABLED=0 . && \
		$(DOCKER_CMD) tag "$(IMAGE_ID)-scratch" "$(IMAGE_NAME):scratch"; \
	fi

push-scratch-image:
	$(DOCKER_CMD) push $(IMAGE_ID)-scratch
ifeq ("$(RELEASE)", "true")
	$(DOCKER_CMD) push "$(IMAGE_NAME):scratch"
endif

sign-scratch-image:
ifneq ("$(wildcard cosign.key)",)
	cosign sign --key cosign.key $(IMAGE_ID)-scratch
else
	@echo "Can't find cosign.key file"
endif

.PHONY: version build deps go-test clean docker
