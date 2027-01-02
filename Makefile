CGO_CFLAGS_ALLOW_PATTERN = -fno-short-enums
HOST_PACKAGES = . ./decimate ./protocol ./host ./spectrum ./internal/... ./cmd/...
TARGET ?= xiao-esp32c3
TARGETS = esp32-coreboard-v2 xiao-esp32c3 xiao-esp32c5 xiao-esp32c6 xiao-esp32s3
EXAMPLE ?= serial
EXAMPLES = capture serial
PORT ?=

REVISION = $(shell git rev-parse HEAD 2>/dev/null || echo unknown)$(shell git diff --quiet HEAD 2>/dev/null || echo -dirty)
TIMESTAMP := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
# Streams on the ESP32-S3 need the second core and more heap. $(1) is the target and $(2) the example.
stream_target = $(if $(findstring esp32s3,$(1)),$(if $(filter serial,$(2)),build/$(1)-stream.json))
target_flags = -target=$(if $(stream_target),$(stream_target) -scheduler=cores,$(1))
# TinyGo rejects -X for variables that do not exist, so only serial gets them.
LDFLAGS_serial = -X main.revision=$(REVISION) -X main.buildDate=$(firstword $(subst T, ,$(TIMESTAMP))) -X main.buildTimestamp=$(TIMESTAMP)

fmt-check:
	test -z "$$(gofmt -l .)"

unit-test:
	go vet $(HOST_PACKAGES)
	go test $(HOST_PACKAGES)

smoke-test: $(foreach t,$(TARGETS),$(addprefix smoke-$(t)-,$(EXAMPLES)))

define smoke
smoke-$(1)-$(2): $(stream_target)
	@mkdir -p build
	CGO_CFLAGS_ALLOW='$$(CGO_CFLAGS_ALLOW_PATTERN)' tinygo build $(target_flags) -size short \
		$$(if $$(LDFLAGS_$(2)),-ldflags='$$(LDFLAGS_$(2))') -o build/$(1)-$(2).elf ./examples/$(2)
endef
$(foreach t,$(TARGETS),$(foreach e,$(EXAMPLES),$(eval $(call smoke,$(t),$(e)))))

# TinyGo needs the full path of a linker script outside of its own tree.
build/%-stream.json: targets/esp32s3-stream.ld Makefile
	@mkdir -p build
	echo '{"inherits": ["$*"], "linkerscript": "$(CURDIR)/$<"}' > $@

flash: $(call stream_target,$(TARGET),$(EXAMPLE))
	CGO_CFLAGS_ALLOW='$(CGO_CFLAGS_ALLOW_PATTERN)' tinygo flash $(call target_flags,$(TARGET),$(EXAMPLE)) $(if $(PORT),-port=$(PORT)) \
		$(if $(LDFLAGS_$(EXAMPLE)),-ldflags='$(LDFLAGS_$(EXAMPLE))') ./examples/$(EXAMPLE)

.PHONY: fmt-check unit-test smoke-test flash
