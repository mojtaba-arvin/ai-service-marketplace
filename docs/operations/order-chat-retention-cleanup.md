# Order-chat retention cleanup

The order-chat cleanup command is an opt-in, one-batch operation. It deletes only rows whose persisted `expires_at` is at or before PostgreSQL's clock and whose persisted `retention_policy_version` is included in an explicit allowlist. It does not choose, create, or extend a retention duration.

## Required configuration

Set these values only after the deployment has an explicit approved retention policy:

- `ORDER_CHAT_RETENTION_CLEANUP_ENABLED=true` — destructive opt-in; the command is disabled otherwise.
- `ORDER_CHAT_RETENTION_POLICY_VERSIONS` — comma-separated allowlist of exact persisted policy-version identifiers (1–20 unique versions).
- `ORDER_CHAT_RETENTION_CLEANUP_BATCH_LIMIT` — required integer from 1 through 500.
- `DATABASE_URL` — the application database.

There is no default retention duration, policy version, allowlist, or batch limit. Missing or invalid configuration fails closed.

## Dry run

The production Compose profile is disabled by default and its default command is non-destructive:

```sh
docker compose --env-file .env.production -f infra/compose.production.yml \
  --profile order-chat-retention-cleanup run --rm order-chat-retention-cleanup
```

The command returns a JSON summary containing a run ID, authorized policy versions, batch limit, bounded eligible count, deleted count, and whether more rows remain. A dry run records metadata-only run evidence but does not delete message rows. It is not evidence that deletion occurred.

## One-shot deletion

After reviewing the dry-run summary and verifying the explicit policy-version allowlist, execute one bounded batch:

```sh
docker compose --env-file .env.production -f infra/compose.production.yml \
  --profile order-chat-retention-cleanup run --rm order-chat-retention-cleanup --once
```

If `has_more` is true, a subsequent one-shot run is safe. Each run uses PostgreSQL row locks with `SKIP LOCKED`; concurrent workers cannot claim the same message row. The database requires the transaction-local `app.order_chat_retention_cleanup=enabled` context before allowing message deletion.

## Evidence and recovery

- Message bodies are deleted only after expiry and policy-version matching.
- Append-only `order_chat_audit_events`, metadata-only `outbox_events`, and Support grant/revoke evidence are not deleted or rewritten.
- `order_chat_retention_cleanup_runs` stores only the run ID, policy-version allowlist, bounded counts, dry-run flag, and `has_more`; it stores no message IDs, bodies, or contact values.
- Deletion and run evidence commit in one transaction. If evidence persistence fails, message deletion rolls back.
- Repeating a completed batch is safe; an empty retry returns zero counts and records the attempt.
- The Compose profile is opt-in and the command is one-shot. Do not configure a scheduler or enable the profile until the adopter's retention policy and allowed versions are explicit.
