GO ?= go
BIN := pivotpath-server
ADDR ?= 127.0.0.1:18080

.PHONY: run build smoke test clean

run: build
	./$(BIN)

build:
	$(GO) build -o $(BIN) ./cmd/pivotpath

smoke:
	bash scripts/smoke.sh

test:
	$(GO) test ./...

clean:
	rm -f $(BIN) pivotpath-server
