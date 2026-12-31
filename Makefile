CGO_CFLAGS_ALLOW_PATTERN = -fno-short-enums
HOST_PACKAGES = . ./protocol ./host ./cmd/...
TARGET ?= xiao-esp32c3

fmt-check:
	test -z "$$(gofmt -l .)"

unit-test:
	go vet $(HOST_PACKAGES)
	go test $(HOST_PACKAGES)

smoke-test:
	@mkdir -p build
	@for example in ./examples/*/; do \
		echo $(TARGET) $$example; \
		CGO_CFLAGS_ALLOW='$(CGO_CFLAGS_ALLOW_PATTERN)' tinygo build -target=$(TARGET) -size short \
			-o build/$$(basename $$example).elf $$example || exit 1; \
	done

.PHONY: fmt-check unit-test smoke-test
