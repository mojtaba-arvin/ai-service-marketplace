BEGIN;

-- FIN-008: append-only evidence for authenticated withdrawal/win outcomes.
-- The row is inserted only after the provider evidence and exact inverse
-- settlement journal have both been verified in one database transaction.
CREATE TABLE IF NOT EXISTS finance_case_terminal_evidence (
    id text PRIMARY KEY,
    case_id text NOT NULL,
    tenant_id text NOT NULL,
    provider_code text NOT NULL CHECK (length(btrim(provider_code)) BETWEEN 2 AND 41),
    provider_event_id text NOT NULL CHECK (length(btrim(provider_event_id)) BETWEEN 1 AND 200),
    provider_idempotency_key text NOT NULL CHECK (length(btrim(provider_idempotency_key)) BETWEEN 1 AND 200),
    provider_reference text NOT NULL CHECK (length(btrim(provider_reference)) BETWEEN 1 AND 200),
    terminal_outcome text NOT NULL CHECK (terminal_outcome IN ('withdrawn','won')),
    amount_minor bigint NOT NULL CHECK (amount_minor > 0),
    currency char(3) NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    observed_at timestamptz NOT NULL,
    verified_at timestamptz NOT NULL,
    evidence_source text NOT NULL CHECK (evidence_source IN ('authenticated_webhook','authoritative_read_only_query')),
    credential_version text NOT NULL CHECK (length(btrim(credential_version)) BETWEEN 1 AND 120),
    evidence_digest bytea NOT NULL CHECK (octet_length(evidence_digest)=32),
    source_attribution_id text NOT NULL,
    source_journal_id text NOT NULL REFERENCES ledger_journals(id) ON DELETE RESTRICT,
    original_case_journal_id text NOT NULL REFERENCES ledger_journals(id) ON DELETE RESTRICT,
    reversal_journal_id text NOT NULL REFERENCES ledger_journals(id) ON DELETE RESTRICT,
    settlement_mapping_id text NOT NULL,
    reconciled_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (case_id),
    UNIQUE (provider_code,provider_event_id),
    UNIQUE (tenant_id,reversal_journal_id),
    FOREIGN KEY (case_id,tenant_id) REFERENCES finance_cases(id,tenant_id) ON DELETE RESTRICT,
    FOREIGN KEY (settlement_mapping_id,tenant_id)
        REFERENCES finance_case_settlement_mappings(id,tenant_id) ON DELETE RESTRICT,
    CHECK (observed_at <= verified_at),
    CHECK (reversal_journal_id <> source_journal_id),
    CHECK (reversal_journal_id <> original_case_journal_id),
    CHECK (source_journal_id <> original_case_journal_id)
);
CREATE INDEX IF NOT EXISTS finance_case_terminal_evidence_tenant_case_idx
    ON finance_case_terminal_evidence(tenant_id,case_id,created_at,id);

ALTER TABLE finance_case_events
    DROP CONSTRAINT IF EXISTS finance_case_events_event_type_check;
ALTER TABLE finance_case_events
    ADD CONSTRAINT finance_case_events_event_type_check CHECK (event_type IN (
        'requested','accepted','provider_unknown','provider_confirmed','failed','reconciled',
        'chargeback_terminal_withdrawn','chargeback_terminal_won'
    ));

DROP TRIGGER IF EXISTS finance_case_terminal_evidence_immutable ON finance_case_terminal_evidence;
CREATE TRIGGER finance_case_terminal_evidence_immutable
    BEFORE UPDATE OR DELETE ON finance_case_terminal_evidence
    FOR EACH ROW EXECUTE FUNCTION reject_finance_case_evidence_mutation();
DROP TRIGGER IF EXISTS finance_case_terminal_evidence_no_truncate ON finance_case_terminal_evidence;
CREATE TRIGGER finance_case_terminal_evidence_no_truncate
    BEFORE TRUNCATE ON finance_case_terminal_evidence
    FOR EACH STATEMENT EXECUTE FUNCTION reject_finance_case_evidence_mutation();

COMMIT;
