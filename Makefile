.PHONY: verify verify-full e2e-growth-editorial

verify:
	bash ./scripts/verify.sh

verify-full:
	bash ./scripts/verify.sh --full

# Real Growth editorial browser/API journey using the disposable Compose PostgreSQL database.
e2e-growth-editorial:
	bash ./scripts/e2e-growth-editorial.sh
