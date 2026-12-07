LANEGRAPH := lanegraph
PRISM := prism
GO ?= go
STATICCHECK ?= staticcheck

.PHONY: all build prism release install install-prism run test test-short bench cover fmt fmt-check vet staticcheck lint check update-golden clean

all: build

build:
	$(GO) build -o $(LANEGRAPH) .
	$(GO) build -o $(PRISM) ./cmd/prism

prism:
	$(GO) build -o $(PRISM) ./cmd/prism

release:
	$(GO) build -trimpath -ldflags "-s -w" -o $(LANEGRAPH) .
	$(GO) build -trimpath -ldflags "-s -w" -o $(PRISM) ./cmd/prism

install:
	$(GO) install .
	$(GO) install ./cmd/prism

install-prism:
	$(GO) install ./cmd/prism

run:
	$(GO) run . $(ARGS)

test:
	$(GO) test ./...

test-short:
	$(GO) test -short ./...

bench:
	$(GO) test ./internal/diff -run '^$$' -bench 'BenchmarkRenderDiff' -benchmem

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
	rm -f $(LANEGRAPH) $(PRISM) coverage.out
