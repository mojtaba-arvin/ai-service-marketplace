-- MSG-004 per-tenant/order/identity rate-limit windows. No defaults are inferred.
CREATE TABLE IF NOT EXISTS order_chat_rate_limits (
 tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
 order_id text NOT NULL CHECK (length(btrim(order_id)) BETWEEN 1 AND 120),
 identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
 operation text NOT NULL CHECK (operation IN ('send','read')),
 window_started_at timestamptz NOT NULL,
 request_count integer NOT NULL CHECK (request_count > 0),
 expires_at timestamptz NOT NULL CHECK (expires_at > window_started_at),
 PRIMARY KEY (tenant_id,order_id,identity_id,operation,window_started_at)
);
CREATE INDEX IF NOT EXISTS order_chat_rate_limits_expiry_idx ON order_chat_rate_limits(expires_at);
COMMENT ON TABLE order_chat_rate_limits IS 'Atomic fixed-window counters scoped to tenant, order, identity and operation; expired rows are reclaimed in bounded SKIP LOCKED batches.';
