# Catena Audit. Targets are filled in as each phase lands.
.PHONY: up down migrate test lint lint-api demo tamper-demo

REDOCLY := npx -y @redocly/cli@2.87.0

up:          ; @echo "make up: not implemented yet (Phase 6)"; exit 1
down:        ; @echo "make down: not implemented yet (Phase 6)"; exit 1
migrate:     ; @echo "make migrate: not implemented yet (Phase 2)"; exit 1
test:        ; go test ./...
lint:        lint-api
lint-api:    ; $(REDOCLY) lint
demo:        ; @echo "make demo: not implemented yet (Phase 6)"; exit 1
tamper-demo: ; @echo "make tamper-demo: not implemented yet (Phase 6)"; exit 1
