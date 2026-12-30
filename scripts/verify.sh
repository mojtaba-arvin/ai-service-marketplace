#!/usr/bin/env bash
set -Eeuo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

FULL=0
if [[ "${1:-}" == "--full" ]]; then
  FULL=1
elif [[ "$#" -gt 0 ]]; then
  echo "Usage: $0 [--full]" >&2
  exit 2
fi

echo "==> Testing production deployment configuration validator"
python3 scripts/validate-deployment-config.py --self-test
echo "==> Testing commit identity policy validator"
python3 scripts/check_commit_identity.py --self-test --self-test-only
echo "==> Testing pull-request merge-method guard"
python3 scripts/check_merge_method.py --self-test-only

echo "==> Testing consumer branch-name policy and pre-tool diagnostics"
python3 scripts/test_validate_branch_name.py
python3 scripts/test_agent_branch_name_hook.py
python3 scripts/validate_branch_name.py work/issue-1107-execution

echo "==> Testing selective Align routing and provider fallback (offline fixtures only)"
python3 scripts/align_ci.py --self-test

echo "==> Testing trusted maintainer authorization policy (offline fixtures only)"
python3 scripts/test_work_item_guard_authorization.py
python3 scripts/test_feature_acceptance_guard.py
python3 scripts/test_branch_maintenance_policy.py
python3 scripts/test_bootstrap_adoption_authorization.py
python3 scripts/test_template_update_authorization.py
echo "==> Align routing and trusted authorization policy tests completed"

echo "==> Testing Flutter mobile path classification"
python3 scripts/classify_mobile_changes.py --self-test

echo "==> Checking whitespace errors"
git diff --check

echo "==> Validating JSON files"
while IFS= read -r -d '' file; do
  python3 -m json.tool "$file" >/dev/null
  echo "    OK $file"
done < <(find . -type f -name '*.json' -not -path './.git/*' -print0)

echo "==> Checking OpenAPI contract invariants"
python3 scripts/check_openapi.py

echo "==> Checking feature-list invariants"
python3 scripts/check_feature_list.py

if [[ -f apps/api/go.mod ]]; then
  if [[ "${VERIFY_SKIP_GO_TESTS:-0}" != "1" ]]; then
    echo "==> Running Go tests"
    (cd apps/api && go test ./...)
  fi
  echo "==> Emitting deterministic M14 AI evaluation report (offline fixtures only)"
  (cd apps/api && go run ./cmd/ai-eval)
fi

echo "==> Checking shell syntax"
while IFS= read -r -d '' file; do
  bash -n "$file"
done < <(find scripts -type f -name '*.sh' -print0)

if [[ "$FULL" -eq 1 ]]; then
  echo "==> Validating and starting local infrastructure"
  docker compose config --quiet
  docker compose up -d --wait
  docker compose exec -T postgres pg_isready -U marketplace -d marketplace
  test "$(docker compose exec -T valkey valkey-cli ping | tr -d '\r')" = "PONG"
  docker compose exec -T nats wget -q -O - http://127.0.0.1:8222/healthz >/dev/null
  echo "    PostgreSQL, Valkey, and NATS are healthy"
fi

echo "==> Testing deployment smoke script with a fake HTTP client"
bash scripts/test-smoke-deployment.sh

echo "==> Verification completed"
