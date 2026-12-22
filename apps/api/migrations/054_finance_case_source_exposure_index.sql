-- FIN-007: support efficient per-source capture exposure aggregation.
-- The transactional row lock and aggregate check live in CreateFinanceCase;
-- this index does not add case columns or enable money movement.
CREATE INDEX IF NOT EXISTS finance_cases_source_attribution_exposure_idx
    ON finance_cases(source_attribution_id,case_type,status)
    INCLUDE (amount_minor);
