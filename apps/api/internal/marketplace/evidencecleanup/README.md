# Retryable incident evidence deletion worker

This package defines the module-private worker orchestration contract. It does not allocate or apply a database migration, start a scheduler, configure retention, or delete evidence on its own.

The repository implementation must atomically claim only explicitly expired rows with no legal hold and a currently approved adopter policy. It must persist `deletion_pending`, a bounded lease and a claim audit before returning rows. Claims use row locking / `SKIP LOCKED`; the worker performs object storage I/O outside the transaction.

Storage deletion is idempotent. A missing object is treated as success. A storage failure records a sanitized category and returns the row to retry eligibility. A crash after object deletion but before tombstone finalization is safe because the next attempt repeats the delete. A failed finalization intentionally leaves the lease to expire.

The policy version and source reference are mandatory. Missing, expired, ambiguous or unapproved policy must never produce a claim. Legal-held and not-yet-expired rows are released defensively and never sent to storage.

Shared state columns, migration allocation, migration runner, durable repository implementation, worker scheduling and backup/key-ring integration remain #232/#502 coordinator work. No universal retention duration or cryptographic-erasure claim is made.

Automatic attempts are capped by an explicit worker configuration (1–25). The durable repository must stop automatic claims at the cap and leave the tombstone pending for an explicitly authorized recovery/replay procedure; it must never silently mark the object deleted.
