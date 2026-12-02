.PHONY: migrate bootstrap dashboard

migrate:
	@if [ -z "$$DATABASE_URL" ] && [ -f .env ]; then set -a; . ./.env; set +a; fi; \
	test -n "$$DATABASE_URL" || { echo "Set DATABASE_URL in .env or the environment"; exit 1; }; \
	psql "$$DATABASE_URL" -v ON_ERROR_STOP=1 -c 'CREATE SCHEMA IF NOT EXISTS lifeos' && \
	go run ./cmd/migrate

bootstrap: migrate
	@if [ -z "$$DATABASE_URL" ] && [ -f .env ]; then set -a; . ./.env; set +a; fi; \
	test -n "$$DATABASE_URL" || { echo "Set DATABASE_URL in .env or the environment"; exit 1; }; \
	go run ./cmd/bootstrap

dashboard:
	@if [ -z "$$DATABASE_URL" ] && [ -f .env ]; then set -a; . ./.env; set +a; fi; \
	test -n "$$DATABASE_URL" || { echo "Set DATABASE_URL in .env or the environment"; exit 1; }; \
	if [ -z "$$PORT" ]; then PORT=8081; export PORT; fi; \
	if [ -z "$$COOKIE_SECURE" ]; then COOKIE_SECURE=false; export COOKIE_SECURE; fi; \
	go run ./cmd/server
