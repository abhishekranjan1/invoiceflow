# InvoiceFlow commands. Go runs locally when installed, otherwise in a container
# through scripts/go-container.sh. CONTAINER=1 forces the container.
ifeq ($(CONTAINER),1)
GO := scripts/go-container.sh go
GOFMT := scripts/go-container.sh gofmt
else
GO := $(shell command -v go >/dev/null 2>&1 && echo go || echo scripts/go-container.sh go)
GOFMT := $(shell command -v gofmt >/dev/null 2>&1 && echo gofmt || echo scripts/go-container.sh gofmt)
endif

# The Go container reaches the Compose stack's published ports on localhost.
export GO_NETWORK ?= host

COMPOSE_DIR  := deploy/compose
COMPOSE_FILES := $(wildcard $(COMPOSE_DIR)/docker-compose*.yml)
COMPOSE_ARGS := $(foreach f,$(COMPOSE_FILES),-f $(f))
# Use the local .env when present, otherwise the committed example.
ENV_FILE := $(if $(wildcard $(COMPOSE_DIR)/.env),$(COMPOSE_DIR)/.env,$(COMPOSE_DIR)/env.example)
COMPOSE := docker compose --project-name invoiceflow --env-file $(ENV_FILE) $(COMPOSE_ARGS)

.PHONY: up down test lint seed test-integration test-feature test-baseline demo-reset demo-check events-tail docker-test

up:
	$(COMPOSE) up -d --build

down:
	$(COMPOSE) down -v

seed:
	$(GO) run ./scripts/seed

test:
	$(GO) test ./...

lint:
	$(GO) vet ./...
	@out="$$($(GOFMT) -l .)"; \
	if [ -n "$$out" ]; then echo "unformatted files:"; echo "$$out"; exit 1; fi

test-integration:
	bash scripts/test-integration.sh

# The scenarios reset the demo data through docker, which the Go container does not have, so the
# test program is compiled with the container's Go and run here on the host.
test-feature:
	$(GO) test -c -tags 'integration feature_dispute_pause' -o bin/scenarios.test ./tests/scenarios
	cd tests/scenarios && ../../bin/scenarios.test -test.v -test.count=1

test-baseline:
	$(GO) test -c -tags integration -o bin/scenarios-baseline.test ./tests/scenarios
	cd tests/scenarios && ../../bin/scenarios-baseline.test -test.v -test.count=1 -test.run TestBaseline

demo-reset:
	bash scripts/demo-reset.sh

# Runs every demo check in name order and stops at the first failure.
demo-check:
	@for f in $$(ls scripts/demo-check-*.sh | sort); do \
		echo "==> $$f"; bash "$$f" || exit 1; \
	done

events-tail:
	docker run --rm -it --network invoiceflow_default natsio/nats-box nats sub '>'

docker-test:
	$(MAKE) test CONTAINER=1
