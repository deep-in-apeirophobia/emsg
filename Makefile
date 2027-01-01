BINARY_NAME := emsgkas
ENCRYPTION_BINARY_NAME := kasenc
BUILD_DIR := dist
STAGING := .staging

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo "dev")
COMMIT  := $(shell git rev-parse --short HEAD 2>/dev/null || echo "unknown")
DATE    := $(shell date -u +"%Y-%m-%dT%H:%M:%SZ")

LDFLAGS := -s -w \
  -X main.Version=$(VERSION) \
  -X main.Commit=$(COMMIT) \
  -X main.Date=$(DATE)

PLATFORMS := \
  linux/amd64 \
  linux/arm64 \
  darwin/amd64 \
  darwin/arm64 \
  windows/amd64 \
  windows/arm64

.PHONY: all package clean tidy test encryption-wasm linux darwin windows $(PLATFORMS)

all: $(PLATFORMS)

# Each platform gets a ready-to-run bundle in dist/: the binary, static/,
# templates/ and the service file. CI uses the same target for releases.
$(PLATFORMS): encryption-wasm
	$(eval OS := $(word 1,$(subst /, ,$@)))
	$(eval ARCH := $(word 2,$(subst /, ,$@)))
	$(eval EXT := $(if $(filter windows,$(OS)),.exe,))
	$(eval NAME := $(BINARY_NAME)-$(OS)-$(ARCH))
	$(eval DIR := $(STAGING)/$(NAME))
	@echo "Building $(OS)/$(ARCH)..."
	mkdir -p $(BUILD_DIR) $(DIR)
	GOOS=$(OS) GOARCH=$(ARCH) CGO_ENABLED=0 \
	  go build -trimpath -ldflags "$(LDFLAGS)" -o $(DIR)/$(BINARY_NAME)$(EXT) .
	cp -r static templates emsgkas.service README.md LICENSE $(DIR)/
	$(if $(filter windows,$(OS)), \
	  cd $(DIR) && zip -qr ../../$(BUILD_DIR)/$(NAME).zip ., \
	  tar -czf $(BUILD_DIR)/$(NAME).tar.gz -C $(DIR) $(BINARY_NAME) static templates emsgkas.service README.md LICENSE)

# The module only works with the wasm_exec.js of the Go version that built it.
encryption-wasm:
	@echo "Building wasm encryption module..."
	install -m 644 "$$(go env GOROOT)/lib/wasm/wasm_exec.js" static/wasm_exec.js
	GOOS=js GOARCH=wasm go build -trimpath -ldflags "-s -w" \
	  -o static/$(ENCRYPTION_BINARY_NAME).wasm ./pkg/encryption
	chmod 644 static/$(ENCRYPTION_BINARY_NAME).wasm

package: all
	cd $(BUILD_DIR) && sha256sum $(BINARY_NAME)-*.tar.gz $(BINARY_NAME)-*.zip > SHA256SUMS

linux:   linux/amd64 linux/arm64
darwin:  darwin/amd64 darwin/arm64
windows: windows/amd64 windows/arm64

tidy:
	go mod tidy

test:
	go test -v -race ./...

clean:
	rm -rf $(BUILD_DIR) $(STAGING)
	rm -f static/$(ENCRYPTION_BINARY_NAME).wasm
