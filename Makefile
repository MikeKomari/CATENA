# Catena Audit. Run `make help` for targets.
.PHONY: help up down clean logs migrate test test-go test-sdk lint lint-go lint-api lint-web lint-sdk demo tamper-demo rewrite-demo verify-offline prod-env prod-up prod-down prod-logs prod-alert-test prod-backup

COMPOSE  := docker compose --env-file .env -f deploy/docker-compose.yml
PROD     := docker compose --env-file .env.prod -f deploy/docker-compose.prod.yml
REDOCLY  := npx -y @redocly/cli@2.87.0
GOLANGCI := go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0

help:
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | sed -E 's/:.*## /\t/' | expand -t 14

up: ## Build and start the stack; creates .env on first run
	@./scripts/init-env.sh
	$(COMPOSE) up -d --build --wait
	@echo "Dashboard: http://localhost:$${WEB_PORT:-3000}"

down: ## Stop the stack (keeps data)
	$(COMPOSE) down

clean: ## Stop the stack and delete its data
	$(COMPOSE) down -v

logs: ## Follow logs
	$(COMPOSE) logs -f

migrate: ## Create roles and apply migrations
	@./scripts/init-env.sh
	$(COMPOSE) run --rm --build migrate

test: test-go test-sdk ## Run all tests

test-go: ## Go unit and integration tests (Docker needed for PostgreSQL)
	go test -race ./...

test-sdk: ## SDK unit tests
	cd sdk/ts && npm ci --no-audit --no-fund && npm test

lint: lint-go lint-api lint-web lint-sdk ## Run all linters

lint-go:
	go vet ./...
	$(GOLANGCI) run ./...

lint-api: ## Lint the OpenAPI contract
	$(REDOCLY) lint

lint-web:
	cd web && npm ci --no-audit --no-fund && npm run lint && npm run typecheck && npm run docs:check

lint-sdk:
	cd sdk/ts && npm ci --no-audit --no-fund && npm run typecheck

demo: ## Create an app, send events with the SDK, verify the chain
	@./scripts/demo.sh

tamper-demo: ## Edit a stored event as superuser and watch verify catch it
	@./scripts/tamper-demo.sh

rewrite-demo: ## Rewrite a chain consistently as superuser; server verify says ok, catena-verify catches it
	@./scripts/rewrite-demo.sh

verify-offline: ## Check an NDJSON export against saved checkpoints: make verify-offline EXPORT=f.ndjson CHECKPOINT=cp.json PUBKEY=<base64>
	@test -n "$(EXPORT)" -a -n "$(CHECKPOINT)" -a -n "$(PUBKEY)" || { echo "usage: make verify-offline EXPORT=<file.ndjson> CHECKPOINT=<file.json> PUBKEY=<base64>"; exit 2; }
	go run ./cmd/catena-verify -export "$(EXPORT)" -checkpoint "$(CHECKPOINT)" -public-key "$(PUBKEY)"

# ---- Production on one VM with an existing PostgreSQL (ADR 0010, runbook "Deploy to the VM") ----

prod-env: ## Create .env.prod with random role passwords
	@./scripts/prod-env.sh

prod-up: ## Build and start production (migrate, api, web, Caddy HTTPS)
	@./scripts/prod-check.sh
	$(PROD) up -d --build --wait

prod-down: ## Stop production (data stays in PostgreSQL)
	$(PROD) down

prod-logs: ## Follow production logs
	$(PROD) logs -f

prod-alert-test: ## Send a test message to ALERT_WEBHOOK_URL from the running api
	$(PROD) exec api /usr/local/bin/api alert-test

prod-backup: ## Dump the Catena database to /var/backups/catena
	@./scripts/backup.sh
