CGO_CFLAGS_ALLOW_PATTERN = -fno-short-enums
HOST_PACKAGES = . ./decimate ./protocol ./host ./spectrum ./cmd/...
TARGET ?= xiao-esp32c3
TARGETS = esp32-coreboard-v2 xiao-esp32c3 xiao-esp32c5 xiao-esp32c6 xiao-esp32s3
EXAMPLE ?= serial
EXAMPLES = capture serial
PORT ?=

REVISION = $(shell git rev-parse HEAD 2>/dev/null || echo unknown)$(shell git diff --quiet HEAD 2>/dev/null || echo -dirty)
TIMESTAMP := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
# STREAM=1 adds streams on the ESP32-S3. They need the second core and more heap.
STREAM_TARGET = build/$(TARGET)-stream.json
# TinyGo rejects -X for variables that do not exist, so only serial gets them.
LDFLAGS_serial = -X main.revision=$(REVISION) -X main.buildDate=$(firstword $(subst T, ,$(TIMESTAMP))) -X main.buildTimestamp=$(TIMESTAMP)

fmt-check:
	test -z "$$(gofmt -l .)"

unit-test:
	go vet $(HOST_PACKAGES)
	go test $(HOST_PACKAGES)

smoke-test: $(foreach t,$(TARGETS),$(addprefix smoke-$(t)-,$(EXAMPLES))) $(if $(filter xiao-esp32s3,$(TARGETS)),smoke-stream)

define smoke
smoke-$(1)-%:
	@mkdir -p build
	CGO_CFLAGS_ALLOW='$$(CGO_CFLAGS_ALLOW_PATTERN)' tinygo build -target=$(1) -size short \
		$$(if $$(LDFLAGS_$$*),-ldflags='$$(LDFLAGS_$$*)') -o build/$(1)-$$*.elf ./examples/$$*
endef
$(foreach t,$(TARGETS),$(eval $(call smoke,$(t))))

smoke-stream: build/xiao-esp32s3-stream.json
	CGO_CFLAGS_ALLOW='$(CGO_CFLAGS_ALLOW_PATTERN)' tinygo build -target=$< -scheduler=cores -size short \
		-ldflags='$(LDFLAGS_serial)' -o build/xiao-esp32s3-stream.elf ./examples/serial

# TinyGo needs the full path of a linker script outside of its own tree.
build/%-stream.json: targets/esp32s3-stream.ld Makefile
	$(if $(findstring esp32s3,$*),,$(error STREAM needs an ESP32-S3 target))
	@mkdir -p build
	echo '{"inherits": ["$*"], "linkerscript": "$(CURDIR)/$<"}' > $@

flash: $(if $(STREAM),$(STREAM_TARGET))
	CGO_CFLAGS_ALLOW='$(CGO_CFLAGS_ALLOW_PATTERN)' tinygo flash -target=$(if $(STREAM),$(STREAM_TARGET) -scheduler=cores,$(TARGET)) $(if $(PORT),-port=$(PORT)) \
		$(if $(LDFLAGS_$(EXAMPLE)),-ldflags='$(LDFLAGS_$(EXAMPLE))') ./examples/$(EXAMPLE)

.PHONY: fmt-check unit-test smoke-test smoke-stream flash
