# Build the ocbox wrapper. Needs Go >= 1.26 – or use the docker-* targets.
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
# image registry baked into the binary (CI sets it), e.g. registry.example.internal/ai-tools or ghcr.io/<owner>
OCBOX_DEFAULT_REGISTRY ?=
# where CI publishes the newest ocbox and SHA256SUMS (for the installers and `ocbox update`)
OCBOX_DOWNLOAD_URL ?=
LDFLAGS := -s -w -X github.com/jupf/opencode-sandbox/internal/oc.Version=$(VERSION) \
	-X github.com/jupf/opencode-sandbox/internal/oc.DefaultRegistry=$(OCBOX_DEFAULT_REGISTRY) \
	-X github.com/jupf/opencode-sandbox/internal/oc.DownloadURL=$(OCBOX_DOWNLOAD_URL)
GO      ?= go
PLATFORMS := linux/amd64 linux/arm64 windows/amd64 windows/arm64
# golang image for the docker-* targets, pinned in tools/Dockerfile
GO_IMAGE  ?= $(shell awk '$$1=="FROM" && $$4=="go" {print $$2}' tools/Dockerfile)

.PHONY: hooks leaks build build-windows test test-race vet lint lint-go lint-python dist installers clean docker-build docker-test docker-dist fetch-lock docs docs-serve docs-lock

build:            ## bin/ocbox for this machine
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o bin/ocbox ./cmd/ocbox

build-windows:    ## bin/ocbox.exe for Windows (x64, Docker Desktop)
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o bin/ocbox.exe ./cmd/ocbox

test:
	$(GO) test -count=1 ./...
	cd llm && $(GO) test -count=1 ./...

test-race:        ## the tests with the race detector (needs cgo, a C compiler)
	CGO_ENABLED=1 $(GO) test -race -count=1 ./...
	cd llm && CGO_ENABLED=1 $(GO) test -race -count=1 ./...

vet:
	test -z "$$(gofmt -l .)" || { gofmt -l .; exit 1; }
	$(GO) vet ./...
	GOOS=windows $(GO) vet ./...
	cd llm && $(GO) vet ./...

# staticcheck is no dependency of the modules: go install builds this version
# (the Go checksum database vouches for its content) into bin/tools.
STATICCHECK_VERSION ?= 2026.2.2
# ruff image, pinned in tools/Dockerfile; RUFF=ruff takes an installed one
RUFF_IMAGE ?= $(shell awk '$$1=="FROM" && $$4=="ruff" {print $$2}' tools/Dockerfile)
RUFF       ?= docker run --rm -v "$(CURDIR)":/src:ro -w /src $(RUFF_IMAGE)

lint: lint-go lint-python  ## what vet does not find: staticcheck (Go), ruff (Python)

lint-go:
	GOBIN="$(CURDIR)/bin/tools" $(GO) install honnef.co/go/tools/cmd/staticcheck@$(STATICCHECK_VERSION)
	bin/tools/staticcheck ./...
	GOOS=windows bin/tools/staticcheck ./...
	cd llm && ../bin/tools/staticcheck ./...

lint-python:      ## rules in ruff.toml
	$(RUFF) check --no-cache

dist:             ## static binaries + SHA256SUMS in dist/
	mkdir -p dist
	for p in $(PLATFORMS); do \
	  os=$${p%/*}; arch=$${p#*/}; ext=; [ $$os = windows ] && ext=.exe; \
	  CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o dist/ocbox-$$os-$$arch$$ext ./cmd/ocbox || exit 1; \
	done
	cd dist && sha256sum ocbox-* > SHA256SUMS

installers:       ## dist/install.sh + dist/install.cmd with OCBOX_DOWNLOAD_URL=<where the binaries are>
	test -n "$(OCBOX_DOWNLOAD_URL)" || { echo "set OCBOX_DOWNLOAD_URL=<url of ocbox-* and SHA256SUMS>"; exit 1; }
	mkdir -p dist
	sed "s#__OCBOX_DOWNLOAD_URL__#$(OCBOX_DOWNLOAD_URL)#" install.sh > dist/install.sh
	sed "s#__OCBOX_DOWNLOAD_URL__#$(OCBOX_DOWNLOAD_URL)#" install.cmd > dist/install.cmd

clean:
	$(RM) bin/ocbox bin/ocbox.exe dist/ocbox-* dist/SHA256SUMS dist/install.sh dist/install.cmd

# same targets without a local Go installation
DOCKER_GO = docker run --rm -u $$(id -u):$$(id -g) -e HOME=/tmp -e GOFLAGS=-buildvcs=false \
	-v "$(CURDIR)":/src -w /src $(GO_IMAGE)

docker-build:
	$(DOCKER_GO) make build VERSION=$(VERSION) OCBOX_DEFAULT_REGISTRY=$(OCBOX_DEFAULT_REGISTRY)

docker-test:
	$(DOCKER_GO) sh -c 'git config --global --add safe.directory "*"; make vet test'

docker-dist:
	$(DOCKER_GO) make dist VERSION=$(VERSION) OCBOX_DEFAULT_REGISTRY=$(OCBOX_DEFAULT_REGISTRY) OCBOX_DOWNLOAD_URL=$(OCBOX_DOWNLOAD_URL)

# fetch/requirements.txt, the lock file with hashes of the fetcher's Python
# packages, from fetch/requirements.in. Runs in the Python image of the
# fetcher (first FROM of fetch/Dockerfile) and, like Dependabot, only takes
# releases that are at least three days old. Versions already in the lock file
# stay when they still fit.
FETCH_PYTHON ?= $(shell awk '$$1=="FROM" {print $$2; exit}' fetch/Dockerfile)

fetch-lock:
	docker run --rm -u $$(id -u):$$(id -g) -e HOME=/tmp -e PIP_UPLOADED_PRIOR_TO=P3D -e PIP_DISABLE_PIP_VERSION_CHECK=1 \
	  -v "$(CURDIR)/fetch":/fetch -w /fetch $(FETCH_PYTHON) sh -c \
	  'pip install -q --user --no-warn-script-location pip-tools && python -m piptools compile -q --strip-extras --generate-hashes --output-file=requirements.txt requirements.in'

# the documentation site (zensical.toml, docs/entwicklung/doku.md), with
# Zensical from the lock file in a virtual environment of its own
DOCS_VENV := .venv-docs
$(DOCS_VENV)/bin/zensical: tools/docs/requirements.txt
	python3 -m venv $(DOCS_VENV)
	$(DOCS_VENV)/bin/pip install -q --disable-pip-version-check --require-hashes --only-binary :all: -r tools/docs/requirements.txt
	touch $@

docs: $(DOCS_VENV)/bin/zensical   ## site/, a broken link is an error
	$(DOCS_VENV)/bin/zensical build --clean --strict

docs-serve: $(DOCS_VENV)/bin/zensical   ## preview on http://localhost:8000
	$(DOCS_VENV)/bin/zensical serve

# tools/docs/requirements.txt from requirements.in, like fetch-lock
docs-lock:
	docker run --rm -u $$(id -u):$$(id -g) -e HOME=/tmp -e PIP_UPLOADED_PRIOR_TO=P3D -e PIP_DISABLE_PIP_VERSION_CHECK=1 \
	  -v "$(CURDIR)/tools/docs":/docs -w /docs $(FETCH_PYTHON) sh -c \
	  'pip install -q --user --no-warn-script-location pip-tools && python -m piptools compile -q --strip-extras --generate-hashes --output-file=requirements.txt requirements.in'

# enable the versioned git hooks (gitleaks secret scan before each commit)
hooks:
	git config core.hooksPath scripts/git-hooks

# secret scan of the whole git history
leaks:
	gitleaks git --redact --no-banner .
