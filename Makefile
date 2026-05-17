BIN := bin/codag
GO  := go

.PHONY: build install run test clean

build:
	$(GO) build -o $(BIN) -ldflags "-s -w" .

install: build
	cp $(BIN) /usr/local/bin/codag
	@echo "installed to /usr/local/bin/codag"

run: build
	./$(BIN) --help

test:
	$(GO) test ./...

clean:
	rm -rf bin
