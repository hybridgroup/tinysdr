CGO_CFLAGS_ALLOW_PATTERN = -fno-short-enums
HOST_PACKAGES = . ./protocol ./host ./spectrum ./cmd/...
TARGET ?= xiao-esp32c3
EXAMPLE ?= serial
EXAMPLES = capture serial
PORT ?=

REVISION = $(shell git rev-parse HEAD 2>/dev/null || echo unknown)$(shell git diff --quiet HEAD 2>/dev/null || echo -dirty)
TIMESTAMP := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
# TinyGo rejects -X for variables that do not exist, so only serial gets them.
LDFLAGS_serial = -X main.revision=$(REVISION) -X main.buildDate=$(firstword $(subst T, ,$(TIMESTAMP))) -X main.buildTimestamp=$(TIMESTAMP)

fmt-check:
	test -z "$$(gofmt -l .)"

unit-test:
	go vet $(HOST_PACKAGES)
	go test $(HOST_PACKAGES)

smoke-test: $(addprefix smoke-,$(EXAMPLES))

smoke-%:
	@mkdir -p build
	CGO_CFLAGS_ALLOW='$(CGO_CFLAGS_ALLOW_PATTERN)' tinygo build -target=$(TARGET) -size short \
		$(if $(LDFLAGS_$*),-ldflags='$(LDFLAGS_$*)') -o build/$*.elf ./examples/$*

flash:
	CGO_CFLAGS_ALLOW='$(CGO_CFLAGS_ALLOW_PATTERN)' tinygo flash -target=$(TARGET) $(if $(PORT),-port=$(PORT)) \
		$(if $(LDFLAGS_$(EXAMPLE)),-ldflags='$(LDFLAGS_$(EXAMPLE))') ./examples/$(EXAMPLE)

.PHONY: fmt-check unit-test smoke-test flash
