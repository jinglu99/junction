KERNELS_DIR := $(CURDIR)/.cache/kernels

UNAME_S := $(shell uname -s)
UNAME_M := $(shell uname -m)
ifeq ($(UNAME_S),Darwin)
  PLATFORM := darwin-$(if $(filter arm64,$(UNAME_M)),arm64,amd64)
else ifeq ($(UNAME_M),aarch64)
  PLATFORM := arm64
else ifneq ($(filter armv7%,$(UNAME_M)),)
  PLATFORM := armv7
else
  PLATFORM := amd64
endif

# CI 会传入已下载的内核；本地默认下载到 .cache/kernels
MIHOMO_BIN ?= $(KERNELS_DIR)/mihomo
export MIHOMO_BIN
JUNCTION_BIN ?= $(CURDIR)/.cache/junction
export JUNCTION_BIN

.PHONY: test e2e kernels web build

test:
	go test -race ./...

kernels:
	@[ -x "$(MIHOMO_BIN)" ] || scripts/fetch-kernels.sh $(PLATFORM) $(KERNELS_DIR)

# 前端构建产物拷进 internal/webui/dist，由 junction 内嵌托管
ZASHBOARD_DIR := $(CURDIR)/.cache/zashboard

web:
	cd web && npm ci && npx vite build
	@[ -f $(ZASHBOARD_DIR)/index.html ] || scripts/fetch-zashboard.sh $(ZASHBOARD_DIR)
	find internal/webui/dist -mindepth 1 ! -name .gitkeep -exec rm -rf {} +
	cp -R web/dist/. internal/webui/dist/
	cp -R $(ZASHBOARD_DIR) internal/webui/dist/ui

build: web
	CGO_ENABLED=0 go build -o $(JUNCTION_BIN) ./cmd/junction

e2e: kernels build
	go test -tags e2e -count=1 ./test/e2e/...
	cd test/e2e && npm ci && npx playwright install chromium && npx playwright test
