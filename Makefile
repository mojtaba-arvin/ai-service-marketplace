.PHONY: verify verify-full e2e-growth-editorial

verify:
	bash ./scripts/verify.sh

verify-full:
	bash ./scripts/verify.sh --full

# Real Growth editorial browser/API journey using the disposable Compose PostgreSQL database.
e2e-growth-editorial:
	docker compose up -d --wait postgres
	DATABASE_URL="$${DATABASE_URL:-postgres://marketplace:marketplace@localhost:5432/marketplace?sslmode=disable}" bash ./scripts/e2e-browser.sh
