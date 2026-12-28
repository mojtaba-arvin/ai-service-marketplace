.PHONY: test build verify verify-full e2e-growth-editorial

# Standard entry points used by contributors and the read-only Task-v1 runner.
test: verify

build:
	cd apps/api && go build ./...
	cd apps/web && npm ci && npm run build
	cd apps/admin && npm ci && npm run build

verify:
	bash ./scripts/verify.sh

verify-full:
	bash ./scripts/verify.sh --full

# Real Growth editorial browser/API journey using the disposable Compose PostgreSQL database.
e2e-growth-editorial:
	bash ./scripts/e2e-growth-editorial.sh
