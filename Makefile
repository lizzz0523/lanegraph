BINARY := lanegraph
GO ?= go
STATICCHECK ?= staticcheck

.PHONY: all build release install run test test-short cover fmt fmt-check vet staticcheck lint check update-golden clean

all: build

build:
	$(GO) build -o $(BINARY) .

release:
	$(GO) build -trimpath -ldflags "-s -w" -o $(BINARY) .

install:
	$(GO) install .

run:
	$(GO) run . $(ARGS)

test:
	$(GO) test ./...

test-short:
	$(GO) test -short ./...

cover:
	$(GO) test ./... -coverprofile=coverage.out
	$(GO) tool cover -func=coverage.out

fmt:
	gofmt -w .

fmt-check:
	@out="$$(gofmt -l .)"; if [ -n "$$out" ]; then echo "gofmt required for:"; echo "$$out"; exit 1; fi

vet:
	$(GO) vet ./...

staticcheck:
	@command -v $(STATICCHECK) >/dev/null 2>&1 || { \
		echo "$(STATICCHECK) not installed; run: $(GO) install honnef.co/go/tools/cmd/staticcheck@latest"; \
		exit 1; \
	}
	$(STATICCHECK) ./...

lint: vet staticcheck

check: fmt-check lint test

update-golden:
	$(GO) test ./internal/core -run Golden -update

clean:
	rm -f $(BINARY) coverage.out
