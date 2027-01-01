# Single-host self-hosted deployment

This is one low-operations deployment topology, not a limitation on the platform's full M1–M14 product scope. It uses: one Go API process, one Next.js web process, one dispatch-expiry worker, PostgreSQL/PostGIS, and Caddy for automatic HTTPS. An optional outbox publisher worker can be enabled when an HTTPS event sink is configured. The default profile does not introduce Kubernetes, Valkey, or NATS.

## Deployment and capability boundary

This Compose profile provides one deployable topology for the currently implemented capabilities. It is not an MVP definition, a restriction of product scope, or evidence that every M1–M14 capability is complete. Use the feature inventory, module specifications, exact-head CI and maintainer acceptance evidence to assess individual capabilities. Do not expose test OTP/session endpoints or treat ledger primitives as evidence of real payment processing.

Database migrations run in a dedicated one-shot `migrate` Compose service before the API is allowed to start. The runner takes a PostgreSQL advisory lock, applies each migration in its own transaction, and records completed versions in `schema_migrations`. API replicas no longer execute DDL during startup; this removes the single-replica restriction caused by concurrent startup migrations. Keep the migration service serialized and do not run manual DDL concurrently with it.

The web application and API must remain on the same public origin. Caddy routes `/v1/*` to the Go API and all other paths to Next.js. Browser sessions use Secure, HttpOnly access/refresh cookies and a separate same-origin CSRF token. Cookie-authenticated unsafe requests require the CSRF header and reject a supplied cross-origin Origin. Non-browser API clients may continue using the Bearer session transport.

## Host prerequisites

- A Linux host with Docker Engine and the Docker Compose plugin.
- A DNS name whose A/AAAA records point to the host.
- Inbound TCP ports 80 and 443 (and UDP 443 if HTTP/3 is desired).
- A working HTTPS OTP delivery endpoint implementing the adapter contract.
- A strong, unique PostgreSQL password; separate OTP and session peppers (at least 32 bytes each); and independent AES-256 keys for incident evidence and offline-sync command payloads.

PostgreSQL is not published on the host network. Only Caddy publishes HTTP/HTTPS ports.

## Configure secrets

Create an untracked .env.production file in the repository root:

```dotenv
SITE_ADDRESS=market.example.com
MARKETPLACE_PUBLIC_ORIGIN=https://market.example.com
POSTGRES_DB=marketplace
POSTGRES_USER=marketplace
POSTGRES_PASSWORD=replace-with-a-strong-unique-password
DATABASE_URL=postgres://marketplace:replace-with-a-strong-unique-password@postgres:5432/marketplace?sslmode=disable
OTP_DELIVERY_URL=https://sms-provider.example.com/v1/messages
OTP_DELIVERY_TOKEN=replace-with-provider-token
OTP_PEPPER=replace-with-at-least-32-random-bytes
SESSION_PEPPER=replace-with-a-different-32-random-bytes
OFFLINE_SYNC_ACTIVE_KEY_ID=legacy
OFFLINE_SYNC_ENCRYPTION_KEY=replace-with-base64-32-random-bytes
DEFAULT_TENANT_ID=market-om
DEFAULT_MARKET_CODE=OM
# Required JSON array of deployment-approved consent.Policy records.
# [] is syntactically valid but leaves consent-protected operations fail-closed.
CONSENT_POLICIES_JSON='[]'
BOOTSTRAP_OPERATOR_PHONE=+96890000000
EVIDENCE_ACTIVE_KEY_ID=2026-11
EVIDENCE_ENCRYPTION_KEYS='{"2026-11":"replace-with-64-hex-characters"}'
EVIDENCE_MAX_BYTES=10485760
EVIDENCE_MAX_PER_REPORT=5
EVIDENCE_ALLOWED_MEDIA_TYPES=application/pdf,image/jpeg,image/png,text/plain
EVIDENCE_CLAMD_ADDRESS=clamav.internal:3310
# Optional; unset means no expiry is applied. Expired evidence is not retrievable.
EVIDENCE_RETENTION_DAYS=
```

Use URL encoding for reserved characters in the PostgreSQL password embedded in DATABASE_URL. Generate peppers on the host, for example with openssl rand -hex 32. Never commit .env.production.

`MARKETPLACE_PUBLIC_ORIGIN` must be the bare HTTPS origin for `SITE_ADDRESS` (for example, `https://market.example.com`). The web renderer uses this explicit value for canonical and Open Graph URLs; it never derives public URLs from request `Host` or forwarded-host headers. The web container calls the API over the private Compose network at `http://api:8080`.

Before every production Compose deployment, run `python3 scripts/validate-deployment-config.py .env.production`. The validator requires the offline-sync key to be valid base64 for exactly 32 bytes and distinct from the OTP/session peppers and evidence key ring. It also requires `CONSENT_POLICIES_JSON` to be a JSON array of policy objects; it validates syntax and shape only, not policy semantics or legal text. An empty array is syntactically valid but leaves consent-protected operations fail-closed. Replace it with approved, versioned policy records before enabling those capabilities; `[]` is not a platform default policy. See `apps/api/internal/consent/README.md` for the registry ownership and schema boundary. Compose deliberately permits an empty offline-sync value so CI can validate the topology without a production secret; the offline-sync API still fails closed with 503 when the key is absent. Do not bypass the deployment validator.

### Offline-sync key backup and recovery

- Generate the 32-byte key once per environment with a cryptographically secure generator and store it only in the deployment secret manager / root-readable production environment file. Keep the file owner-only (for example, mode `0600`); never commit it, attach it to tickets, include it in CI artifacts, or print it in diagnostics.
- Back up the key separately from PostgreSQL snapshots in an encrypted, access-controlled secret escrow. Require two-person approval for recovery access and record the secret version/owner in the deployment inventory without recording the value.
- A database restore is not complete until the matching `OFFLINE_SYNC_ENCRYPTION_KEY` is restored into the API environment, validated, and the API starts with offline sync enabled. Restore the key before replaying or reading encrypted journal rows.
- If the key is lost, existing encrypted offline-command payloads cannot be decrypted. Keep offline sync disabled and preserve the database/backup; do not replace the key with a new value and pretend historical rows are recoverable.
- Do not rotate this single-key setting in place. Versioned key IDs, mixed-key reads and safe re-encryption/retirement are tracked separately in #657.

### Professional offline-sync encryption

Generate a dedicated 32-byte random key on the deployment host and store its base64 output in the untracked environment file or approved secret manager:

```sh
openssl rand -base64 32
```

For legacy single-key mode, set the result as OFFLINE_SYNC_ENCRYPTION_KEY with OFFLINE_SYNC_ACTIVE_KEY_ID=legacy. For versioned rotation, use OFFLINE_SYNC_ENCRYPTION_KEYS and set OFFLINE_SYNC_ACTIVE_KEY_ID to an entry in that JSON key ring. Do not reuse OTP_PEPPER, SESSION_PEPPER or any EVIDENCE_ENCRYPTION_KEYS value. The production Compose API service passes these secrets to the API; the deployment validator requires every configured key to be strict base64 decoding to exactly 32 bytes. The offline-sync endpoint returns 503 and fails closed if the key ring is absent or invalid.

The current journal stores ciphertext without a key identifier. **Do not rotate or replace this key in place.** Losing or replacing it makes existing encrypted offline command payloads unrecoverable. Store a separately protected recovery copy alongside the database backup set, but keep the key outside the database and off-host backup archive. Versioned key IDs, staged rotation and re-encryption are tracked separately in #657; until that work is complete, treat this key as immutable for the lifetime of the journal data.

### Private incident evidence

The API requires a private persistent storage volume, an AES-256 key ring and a reachable ClamAV `clamd` service on a private network. Generate a new evidence key with `openssl rand -hex 32`; keep the value in the untracked environment file or a secret manager, never in Git or PostgreSQL. `EVIDENCE_ENCRYPTION_KEYS` is a JSON object keyed by immutable key IDs. Keep every historical key needed to decrypt existing objects when rotating: add the new key, change `EVIDENCE_ACTIVE_KEY_ID`, deploy, then retire an old key only after its objects have been securely re-encrypted and verified. Back up the key ring separately from the encrypted evidence volume and database; loss of a key makes its evidence unrecoverable.

Compose creates a named `evidence_data` volume with owner UID 10001 and mode 0700. The initial adapter stores authenticated-encrypted objects outside the web root with mode 0600. The scanner address must resolve to a trusted private clamd endpoint; scanner timeout, unavailability or a non-OK response rejects uploads. The API does not fall back to unscanned or plaintext storage.

`EVIDENCE_RETENTION_DAYS` is optional and has no default. When explicitly set, it assigns an expiry at upload; an authorized evidence manager may later set, change or explicitly clear an individual expiry through `PATCH /v1/operator/incidents/{report_id}/evidence/{evidence_id}/lifecycle`. The same endpoint sets/clears `legal_hold` and requires a bounded non-empty reason. Only an active same-tenant operator with the separate `incident:evidence:manage` grant may call it; `incident:review` and Support membership do not imply this authority. Lifecycle changes and before/after snapshots are written to append-only evidence audit storage in the same transaction. A legal hold overrides expiry denial only for an otherwise-authorized reporter or reviewer; it does not grant read access to the evidence manager.

Example explicit policy update (use an adopter-approved timestamp; no platform duration is implied):

```http
PATCH /v1/operator/incidents/{report_id}/evidence/{evidence_id}/lifecycle
Content-Type: application/json

{"retention_expires_at":"<adopter-approved RFC3339 timestamp>","legal_hold":true,"reason":"Adopter-approved preservation instruction"}
```

Send `retention_expires_at: null` to explicitly clear an expiry. No retention default is inferred. The API does not delete bytes inline. The separate worker is opt-in and acts only on a non-null, due `retention_expires_at` with `legal_hold=false`; null expiry means no deletion. It commits `deletion_pending` and a claim audit before storage I/O, uses row locks/leases/claim tokens, retries failures, and permanently retains a `deleted` metadata tombstone plus outcome audit. Missing objects are treated as already absent only after the storage adapter confirms durable absence. The worker periodically inventories storage using opaque SHA-256 fingerprints, records append-only orphan detection/link events and never deletes unknown objects.

Build and start the worker only after the adopter's explicit retention/deletion policy has been approved and configured:

```sh
docker compose --env-file .env.production -f infra/compose.production.yml build api
docker compose --env-file .env.production -f infra/compose.production.yml --profile evidence-retention up -d evidence-retention-worker
docker compose --env-file .env.production -f infra/compose.production.yml logs --tail=100 evidence-retention-worker
```

Worker controls are not retention policy: `EVIDENCE_RETENTION_POLL_SECONDS` (default 30; allowed 1–3600), `EVIDENCE_RETENTION_BATCH_SIZE` (default 25; allowed 1–500), `EVIDENCE_RETENTION_LEASE_SECONDS` (default 60; allowed 1–900), and `EVIDENCE_ORPHAN_INVENTORY_INTERVAL_SECONDS` (default 3600; allowed 60–86400). The worker uses the same database, encrypted evidence volume and key ring as the API. It does not purge backups or perform arbitrary orphan cleanup. Adopters must configure backup expiry separately under their approved policy.

For a one-shot key rotation, first stop API and retention-worker writes, keep every historical key, and resolve pending orphan inventory. Then run the built utility against the same volume and key ring:

```sh
docker compose --env-file .env.production -f infra/compose.production.yml stop api
docker compose --env-file .env.production -f infra/compose.production.yml --profile evidence-retention stop evidence-retention-worker
docker compose --env-file .env.production -f infra/compose.production.yml run --rm --no-deps \
  -e EVIDENCE_KEY_ROTATION_CONFIRM_OFFLINE=true \
  --entrypoint /app/evidence-key-rotation api
```

The utility atomically re-encrypts active/pending objects, rereads and verifies plaintext, and appends start/result audit events. It refuses to proceed while orphan inventory is pending. It does not retire historical keys and does not replace the required coordinated database + evidence-volume + key-ring restore rehearsal. Do not retire a historical key until that rehearsal and the exact operational rotation evidence have been reviewed.

## Seed the initial market catalog and professional

The following example uses Oman values because the repository's existing examples use +968 and OMR. Replace them if the launch market is different. The market code must be a two-letter ISO country code; DEFAULT_TENANT_ID is an internal tenant identifier and must match across the API and seed data.

After the `migrate` service has completed successfully and the API is healthy, load one sample category, price menu, operator identity, and professional profile. The operator phone must exactly match BOOTSTRAP_OPERATOR_PHONE. Both phone numbers must be real E.164 numbers that can receive OTPs.

```sh
set -a
. ./.env.production
set +a
docker compose --env-file .env.production -f infra/compose.production.yml exec -T postgres \
  psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" \
  -v market_code="$DEFAULT_MARKET_CODE" \
  -v tenant_id="$DEFAULT_TENANT_ID" \
  -v locale=en -v currency=OMR -v timezone=Asia/Muscat -v policy_version=sample-policy-v1 \
  -v category_id=mvp-home-cleaning -v category_slug=home-cleaning \
  -v category_name="Home cleaning" -v category_description="Standard home cleaning service" \
  -v menu_id=mvp-home-cleaning-standard -v service_code=standard-cleaning \
  -v price_version_id=sample-home-cleaning-standard-v1 -v price_minor=2500 \
  -v operator_phone="$BOOTSTRAP_OPERATOR_PHONE" \
  -v professional_phone="+96890000001" -v professional_name="Demo Professional" \
  -v region_code=Muscat -v city_code=Muscat -v area_code=Al-Khuwair \
  -f - < scripts/seed-mvp.sql
```

The sample price is 2.500 OMR in the currency's minor-unit representation. Change the amount, locale, timezone, area, and sample professional phone before using the seed for a different market. The professional remains inactive and unverified until the operator verifies the profile and skill through the operator API.


The OTP delivery adapter sends an HTTPS POST with a bearer token and an idempotency key. Verify the provider request/response contract before enabling sign-in. Missing or invalid delivery configuration must fail startup rather than silently falling back to test authentication.

Outbox events are committed transactionally with their business changes. The default Compose profile persists them in PostgreSQL but does not send them to an external destination. When an HTTPS event sink is available, configure `OUTBOX_PUBLISH_URL`, `OUTBOX_PUBLISH_TOKEN`, and optionally `OUTBOX_WORKER_ID`, then enable the optional worker:

```sh
docker compose --env-file .env.production -f infra/compose.production.yml --profile outbox up -d outbox-worker
docker compose --env-file .env.production -f infra/compose.production.yml logs --tail=100 outbox-worker
```

The publisher sends each event with its database event ID as the `Idempotency-Key`. The sink must deduplicate that key because delivery is at-least-once. Network errors and transient HTTP responses are retried; non-retryable 4xx responses are dead-lettered. Do not enable this profile until the sink contract and idempotency behavior are verified.

## Deploy

Run from the repository root:

```sh
python3 scripts/validate-deployment-config.py .env.production
docker compose --env-file .env.production -f infra/compose.production.yml config --quiet
docker compose --env-file .env.production -f infra/compose.production.yml up -d --build
docker compose --env-file .env.production -f infra/compose.production.yml ps
docker compose --env-file .env.production -f infra/compose.production.yml logs --tail=100 migrate api web caddy dispatch-worker
```

Caddy obtains and renews certificates automatically after DNS and firewall configuration are correct. Verify both process liveness and database readiness, then run the public smoke check:

```sh
BASE_URL="https://$(grep '^SITE_ADDRESS=' .env.production | cut -d= -f2-)" \\
  HTTP_BASE_URL="http://$(grep '^SITE_ADDRESS=' .env.production | cut -d= -f2-)" \\
  bash scripts/smoke-deployment.sh
```

- `/healthz` is process liveness: HTTP 200 means the API process can answer requests. It does not assert PostgreSQL availability.
- `/readyz` is dependency readiness: HTTP 200 with `{"status":"ready"}` means PostgreSQL is reachable; HTTP 503 means the instance must not receive application traffic.
- Docker's API healthcheck and the deployment smoke test use `/readyz`. Caddy actively probes `/readyz` and removes an unready API upstream from `/v1/*` routing; the liveness and readiness endpoints themselves remain directly observable. Do not use liveness alone as a deployment-success signal.

## Application rollback

Record the currently deployed Git SHA (or immutable release tag), API/Web image IDs, migration version, and a fresh off-host database backup before each release. Keep the previous source revision available locally and do not overwrite or delete its release tag.

For a failed application release whose migrations are backward-compatible with the previous application version:

```sh
# Run in the deployment checkout. Replace with the exact previously deployed SHA.
git fetch --tags origin
git checkout <previous-release-sha>
python3 scripts/validate-deployment-config.py .env.production
docker compose --env-file .env.production -f infra/compose.production.yml config --quiet
docker compose --env-file .env.production -f infra/compose.production.yml build api web
docker compose --env-file .env.production -f infra/compose.production.yml up -d --no-deps api web dispatch-worker caddy
docker compose --env-file .env.production -f infra/compose.production.yml ps
```

Run `scripts/smoke-deployment.sh` again and record the restored SHA. Keep the current database and all migration records: **do not run down migrations or delete migration history**. The migration runner intentionally applies forward-only, transactional migrations; application rollback is safe only while the previous application remains compatible with the expanded schema.

If a migration is not backward-compatible or data was corrupted, stop API and worker writes, preserve the failed database for investigation, and restore the pre-deploy backup into a separately verified database before switching `DATABASE_URL` back to it. Restore the matching encrypted evidence volume and its separately stored evidence key ring as well; a PostgreSQL dump alone cannot restore private evidence objects. Verify the restored database and evidence before restarting API/workers. Never overwrite the only backup or attempt an untested in-place schema downgrade.

After rollback, leave the failed release and its logs available for diagnosis. A rollback is not complete until the HTTPS smoke check, application journey checks, and data-integrity checks pass.

## Backup and restore

Create a logical backup:

```sh
docker compose --env-file .env.production -f infra/compose.production.yml exec -T postgres pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Fc > marketplace-$(date -u +%Y%m%dT%H%M%SZ).dump
```

Restore into a separately created empty database first; do not overwrite the live database as the first recovery step:

```sh
docker compose --env-file .env.production -f infra/compose.production.yml exec -T postgres \\
  createdb -U "$POSTGRES_USER" marketplace_restore
cat marketplace.dump | docker compose --env-file .env.production -f infra/compose.production.yml exec -T postgres \\
  pg_restore --exit-on-error --no-owner --no-privileges -U "$POSTGRES_USER" -d marketplace_restore
docker compose --env-file .env.production -f infra/compose.production.yml exec -T postgres \\
  psql -U "$POSTGRES_USER" -d marketplace_restore -c "SELECT count(*) FROM schema_migrations"
```

Validate application reads and expected migration history against the restored database before scheduling a controlled cutover. For an actual recovery, stop API and worker writes, preserve the failed database, switch the deployment's `DATABASE_URL` to the verified restored database, then recreate the API and workers. Do not drop the failed database until recovery is accepted.

The PostgreSQL dump does not contain encrypted incident-evidence files. Back up the named `evidence_data` volume separately using a Docker volume backup procedure, and store the evidence AES key ring and every required offline-sync key-ring entry independently in the approved secret manager. Verify that both the evidence archive and every key needed by its objects can be recovered. Keep encrypted backups off-host.

## Analytics projection operations

The optional `analytics` Compose profile is disabled by default. The live worker consumes only the configured tenant's active generation; the one-shot `/app/analytics-rebuild` command performs historical replay, validation and atomic cutover. See [the analytics worker and rebuild runbook](../apps/api/internal/analytics/worker.md) for implementation semantics.

### Production rebuild change procedure

Do not run a rebuild as part of ordinary deployment or without an approved change window. Before starting:

1. Record the exact deployed API image/release SHA and the target tenant.
2. Take a fresh PostgreSQL backup, copy it off-host, and verify that it restores into an isolated empty database.
3. Choose a fresh generation ID that has never been active. Record the currently active generation as the rollback target.
4. Confirm the database has sufficient disk/IO headroom and arrange monitoring for PostgreSQL load, worker logs, pending-event counts, fact/quarantine counts and API analytics readiness.
5. Do not delete or reuse the old generation. A nonzero quarantine count is accounted for but those events do not become metric facts.

Stop the currently configured analytics worker so an old-generation process cannot remain running after cutover:

```sh
docker compose --env-file .env.production -f infra/compose.production.yml --profile analytics stop analytics-worker
```

Set `ANALYTICS_GENERATION_ID` to the new generation and `ANALYTICS_REBUILD_CONFIRM` to the exact `tenant-id:generation-id` pair in the untracked production environment file. Then build the API image and run the one-shot rebuild:

```sh
docker compose --env-file .env.production -f infra/compose.production.yml build api
docker compose --env-file .env.production -f infra/compose.production.yml --profile analytics run --rm --no-deps --entrypoint /app/analytics-rebuild analytics-worker
```

A successful command means the generation passed its source/processed/fact/quarantine checks and its active pointer was switched atomically. It does not prove event-time finality, finance close or independent metric acceptance. Recreate the live worker with the same new generation configuration:

```sh
docker compose --env-file .env.production -f infra/compose.production.yml --profile analytics up -d --no-deps --force-recreate analytics-worker
docker compose --env-file .env.production -f infra/compose.production.yml logs --tail=100 analytics-worker
```

Observe that the worker starts with the new generation, pending events drain, analytics summary readiness recovers, and no unexplained quarantine or database-load regression occurs. Record before/after counts, checksum, timestamps, deployed SHA and operator in the change record. Events committed after the rebuild's cutover snapshot are expected to be consumed by this restarted worker.

### Rollback

If the new worker handoff or post-cutover checks fail, stop it. Set `ANALYTICS_GENERATION_ID` to the retained prior generation, set `ANALYTICS_REBUILD_MODE=rollback`, and set the confirmation to the same `tenant-id:generation-id` pair. Run the one-shot command above. It catches up and validates the retained generation before atomically restoring its pointer. Recreate the worker using that restored generation ID, then clear `ANALYTICS_REBUILD_MODE`. Preserve both generations and the backup until recovery is accepted. Never manually update generation tables or the active pointer.

## Owner-only deployment actions

Repository changes cannot provision a host, control DNS, create a provider account, or obtain production secrets. Before requesting a public demonstration deployment, the maintainer/operator must supply and verify:

1. **Host and DNS:** Linux host with Docker Engine and Compose v2; a chosen hostname; A/AAAA records pointing to the host; inbound TCP 80/443 (UDP 443 optional). Confirm DNS propagation from outside the host.
2. **OTP delivery:** a non-production HTTPS provider endpoint and bearer token implementing the documented idempotent delivery contract. Do not use the loopback E2E OTP capture server or any test OTP adapter.
3. **Secrets:** independently generated PostgreSQL password, OTP pepper, session pepper, offline-sync AES-256 key, and evidence AES-256 key ring. Keep `.env.production` outside Git with restrictive permissions (for example `chmod 600`); never paste values into an Issue or PR.
4. **Private evidence scanning:** a reachable private ClamAV `clamd` host:port on a network inaccessible from the public Internet, plus persistent encrypted evidence volume storage.
5. **Backup destination:** approved off-host encrypted backup storage, access policy, retention owner, and a tested retrieval path for both PostgreSQL dumps and evidence-volume archives. Keep evidence keys in a separately recoverable secret store.
6. **Optional integrations:** an HTTPS outbox sink and token only if event delivery is required. Leave the outbox profile disabled otherwise.

Once these owner-only prerequisites exist, create `.env.production` from the configuration example above, run the validator and Compose preflight, deploy the reviewed immutable Git SHA, run `scripts/smoke-deployment.sh`, execute the browser journey against the deployed environment, and rehearse database plus evidence restore from the real off-host destination. Record the hostname, deployed SHA, migration history, smoke/E2E outcomes, backup object identifiers, restore result and operator in the deployment change record. Do not record secret values.

## Known limitations before public use

- Browser sessions use Secure, HttpOnly access/refresh cookies, a same-origin CSRF token, and Origin validation for cookie-authenticated mutations. Production-mode browser/API E2E and the clean-database PostgreSQL backup/restore rehearsal are merged in PR #74; these prove repository/CI behavior, not a public deployment.
- The customer booking → operator verification/dispatch → professional acceptance → customer status browser journey is covered by the merged production-mode E2E. A public deployed smoke test is still required.
- CI backup/restore rehearsal against a disposable PostgreSQL service is merged in PR #74; production backup storage, off-host retention and restore must still be rehearsed on the actual host.
- Maintainer-led release verification against a clean deployed environment remains required; a separate QA operator or external sign-off is not a project gate.
- The OTP adapter requires a real provider endpoint and token.
- The initial service catalog and sample professional must be seeded for the configured market before the UI can create a booking.
- Payment capture, escrow movement, refunds, and settlement are not enabled.
- The initial profile supports multiple API replicas after the one-shot migration service completes, but does not include managed database failover.
- Outbox events are persisted but remain unpublished unless the optional outbox profile is enabled with a real HTTPS sink and idempotency support.
- A host, DNS name, OTP credentials, optional outbox sink credentials, and secret values must be supplied by the operator; none are stored in the repository.


## Project acceptance policy

No separate independent QA operator, acceptance worker, or external sign-off is required. The project maintainer accepts work after reviewing implementation, automated tests/evaluations, exact-head required CI/security checks, and recorded evidence. Technical gates remain mandatory; merge alone is not acceptance.


## Offline-sync versioned encryption keys and rotation (Issue #657)

The legacy OFFLINE_SYNC_ENCRYPTION_KEY remains supported as the key ID legacy. Existing journal rows are migrated with key_id=legacy without rewriting their ciphertext. New rows use OFFLINE_SYNC_ACTIVE_KEY_ID from OFFLINE_SYNC_ENCRYPTION_KEYS when a key ring is configured.

The key-ring environment variable is a JSON object mapping stable key IDs to base64-encoded independent 32-byte AES keys. Example shape (replace every value with independently generated secret material):

```dotenv
OFFLINE_SYNC_ACTIVE_KEY_ID=2026-12-a
OFFLINE_SYNC_ENCRYPTION_KEYS='{"legacy":"<base64-legacy-32-byte-key>","2026-12-a":"<base64-new-32-byte-key>"}'
```

During a key transition, retain every old key in the ring so rows written with that key remain decryptable. The old single-key variable may be supplied as a compatibility source for the legacy key; if both the ring and single-key setting contain legacy, they must match exactly. Key IDs are bounded identifiers, not secret values. Never log the JSON or decoded key bytes. Do not reuse OTP/session peppers or evidence-encryption keys. Before running a rotation, deploy the new active key ID and complete the rollout on every API instance so no old instance continues writing with the prior key. Run only one rotation configuration at a time; all maintenance workers must use the same active key ID and key ring.

Migration 051 adds key IDs and an append-only per-command rotation audit. The bounded maintenance utility re-encrypts journal rows in independently committed batches, using row locks and SKIP LOCKED. It decrypts each row with its stored key ID, encrypts with the active key ID, records old/new ciphertext SHA-256 digests and key IDs, then updates only the ciphertext/key ID. It does not change command identity, payload hash, sequence, state, result or audit history. A crash rolls back the current batch; committed batches are safe to resume.

The rotation utility is not started by the API or normal Compose startup. After a maintenance window and a verified backup, explicitly run it with the confirmation token and a stable rotation ID:

```sh
OFFLINE_SYNC_ROTATION_CONFIRM=REENCRYPT_OFFLINE_SYNC_COMMANDS \
OFFLINE_SYNC_ROTATION_ID=offline-sync-rotation-2026-12-a \
OFFLINE_SYNC_ROTATION_BATCH_SIZE=100 \
docker compose --env-file .env.production --profile offline-sync-key-rotation run --rm offline-sync-key-rotation
```

The command prints only batch counts, the rotation ID, active key ID and remaining live key IDs. It never prints payloads or key material. Re-run with the same rotation ID after an interrupted run; already committed rows have the active key ID and are skipped. The utility never removes a key or claims that backups are re-encrypted.

Before removing an old key from the secret manager, verify independently that:
- no live journal row uses the old key ID (the utility reports live key IDs);
- every database backup, WAL/archive, off-host snapshot and restore point that may contain old-key ciphertext is either expired under the adopter-approved backup policy or has a verified key-retention plan;
- a restore rehearsal can load the required key ring and decrypt representative journal rows;
- the immutable rotation audit remains present and readable.

Do not retire an old key solely because the live database reports zero rows. Backup inventory is external evidence. If an old key is lost or unavailable, the rotation batch fails closed and leaves the affected rows unchanged. Never overwrite an existing key ID with new bytes.


### Order-chat retention cleanup

Order-chat message cleanup is a separate opt-in one-shot command, not part of API startup or the default worker profile. It is disabled unless `ORDER_CHAT_RETENTION_CLEANUP_ENABLED=true`, requires an explicit `ORDER_CHAT_RETENTION_POLICY_VERSIONS` allowlist and a validated `ORDER_CHAT_RETENTION_CLEANUP_BATCH_LIMIT` (1–500), and has no default retention duration or policy version. The production Compose profile defaults to a dry run; use the documented `--once` invocation only after the dry-run summary and adopter-approved policy versions have been checked. The database independently requires the transaction-local cleanup context and preserves append-only audit/outbox evidence. See [order-chat retention cleanup](../docs/operations/order-chat-retention-cleanup.md) for the full runbook.
