CREATE TABLE IF NOT EXISTS academy_modules (
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    id text NOT NULL CHECK (id ~ '^[0-9a-f]{32}$'),
    created_by_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, id)
);

CREATE TABLE IF NOT EXISTS academy_module_versions (
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    id text NOT NULL CHECK (id ~ '^[0-9a-f]{32}$'),
    module_id text NOT NULL,
    version bigint NOT NULL CHECK (version > 0),
    locale text NOT NULL CHECK (locale ~ '^[a-z]{2,3}(-[A-Z]{2})?$'),
    title text NOT NULL CHECK (length(btrim(title)) BETWEEN 1 AND 240),
    content text NOT NULL CHECK (length(content) BETWEEN 1 AND 1000000),
    content_sha256 char(64) NOT NULL CHECK (content_sha256 ~ '^[0-9a-f]{64}$'),
    published_at timestamptz NOT NULL,
    published_by_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, id),
    UNIQUE (tenant_id, module_id, locale, version),
    FOREIGN KEY (tenant_id, module_id)
        REFERENCES academy_modules(tenant_id, id) ON DELETE RESTRICT
);

CREATE INDEX IF NOT EXISTS academy_module_versions_tenant_locale_published_idx
    ON academy_module_versions (tenant_id, locale, published_at DESC);

CREATE TABLE IF NOT EXISTS academy_assessments (
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    id text NOT NULL CHECK (id ~ '^[0-9a-f]{32}$'),
    version bigint NOT NULL CHECK (version > 0),
    module_id text NOT NULL,
    module_locale text NOT NULL CHECK (module_locale ~ '^[a-z]{2,3}(-[A-Z]{2})?$'),
    module_version bigint NOT NULL CHECK (module_version > 0),
    pass_threshold_basis_points integer NOT NULL CHECK (pass_threshold_basis_points BETWEEN 1 AND 10000),
    max_attempts integer NOT NULL CHECK (max_attempts > 0),
    content_sha256 char(64) NOT NULL CHECK (content_sha256 ~ '^[0-9a-f]{64}$'),
    published_at timestamptz NOT NULL,
    published_by_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, id, version),
    FOREIGN KEY (tenant_id, module_id, module_locale, module_version)
        REFERENCES academy_module_versions(tenant_id, module_id, locale, version) ON DELETE RESTRICT
);

CREATE INDEX IF NOT EXISTS academy_assessments_tenant_module_published_idx
    ON academy_assessments (tenant_id, module_id, published_at DESC);

CREATE TABLE IF NOT EXISTS academy_assessment_skills (
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    assessment_id text NOT NULL,
    assessment_version bigint NOT NULL,
    category_id text NOT NULL CHECK (length(btrim(category_id)) BETWEEN 1 AND 120 AND category_id = btrim(category_id)),
    PRIMARY KEY (tenant_id, assessment_id, assessment_version, category_id),
    FOREIGN KEY (tenant_id, assessment_id, assessment_version)
        REFERENCES academy_assessments(tenant_id, id, version) ON DELETE RESTRICT,
    FOREIGN KEY (category_id)
        REFERENCES service_categories(id) ON DELETE RESTRICT
);

CREATE INDEX IF NOT EXISTS academy_assessment_skills_category_idx
    ON academy_assessment_skills (category_id, tenant_id, assessment_id, assessment_version);

CREATE TABLE IF NOT EXISTS academy_assessment_questions (
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    assessment_id text NOT NULL,
    assessment_version bigint NOT NULL,
    question_id text NOT NULL CHECK (length(btrim(question_id)) BETWEEN 1 AND 120 AND question_id = btrim(question_id)),
    prompt text NOT NULL CHECK (length(btrim(prompt)) BETWEEN 1 AND 4000),
    option_ids jsonb NOT NULL CHECK (
        CASE WHEN jsonb_typeof(option_ids) = 'array'
        THEN jsonb_array_length(option_ids) BETWEEN 2 AND 20
        ELSE false END
    ),
    correct_option_id text NOT NULL CHECK (length(btrim(correct_option_id)) BETWEEN 1 AND 120 AND correct_option_id = btrim(correct_option_id)),
    sort_order integer NOT NULL CHECK (sort_order > 0),
    PRIMARY KEY (tenant_id, assessment_id, assessment_version, question_id),
    UNIQUE (tenant_id, assessment_id, assessment_version, sort_order),
    FOREIGN KEY (tenant_id, assessment_id, assessment_version)
        REFERENCES academy_assessments(tenant_id, id, version) ON DELETE RESTRICT,
    CHECK (option_ids ? correct_option_id)
);

CREATE TABLE IF NOT EXISTS academy_attempts (
    id text PRIMARY KEY CHECK (id ~ '^[0-9a-f]{32} text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    assessment_id text NOT NULL,
    assessment_version bigint NOT NULL,
    attempt_number integer NOT NULL CHECK (attempt_number > 0),
    idempotency_key text NOT NULL CHECK (length(idempotency_key) BETWEEN 1 AND 120 AND idempotency_key = btrim(idempotency_key)),
    request_sha256 char(64) NOT NULL CHECK (request_sha256 ~ '^[0-9a-f]{64}$'),
    answer_sha256 char(64) NOT NULL CHECK (answer_sha256 ~ '^[0-9a-f]{64}$'),
    assessment_content_sha256 char(64) NOT NULL CHECK (assessment_content_sha256 ~ '^[0-9a-f]{64}$'),
    pass_threshold_basis_points integer NOT NULL CHECK (pass_threshold_basis_points BETWEEN 1 AND 10000),
    correct_count integer NOT NULL CHECK (correct_count >= 0),
    question_count integer NOT NULL CHECK (question_count BETWEEN 1 AND 100),
    score_basis_points integer NOT NULL CHECK (score_basis_points BETWEEN 0 AND 10000),
    passed boolean NOT NULL,
    submitted_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, professional_identity_id, idempotency_key),
    UNIQUE (tenant_id, professional_identity_id, assessment_id, assessment_version, attempt_number),
    FOREIGN KEY (tenant_id, assessment_id, assessment_version)
        REFERENCES academy_assessments(tenant_id, id, version) ON DELETE RESTRICT,
    CHECK (correct_count <= question_count),
    CHECK (score_basis_points = (correct_count * 10000 / question_count)),
    CHECK (passed = (score_basis_points >= pass_threshold_basis_points))
);

CREATE INDEX IF NOT EXISTS academy_attempts_professional_submitted_idx
    ON academy_attempts (tenant_id, professional_identity_id, submitted_at DESC);

CREATE INDEX IF NOT EXISTS academy_attempts_assessment_attempt_idx
    ON academy_attempts (tenant_id, assessment_id, assessment_version, professional_identity_id, attempt_number);

CREATE OR REPLACE FUNCTION prevent_academy_mutation()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    RAISE EXCEPTION '% is immutable; publish a new version instead', TG_TABLE_NAME;
END;
$$;

DROP TRIGGER IF EXISTS academy_modules_immutable ON academy_modules;
CREATE TRIGGER academy_modules_immutable
    BEFORE UPDATE OR DELETE ON academy_modules
    FOR EACH ROW EXECUTE FUNCTION prevent_academy_mutation();

DROP TRIGGER IF EXISTS academy_module_versions_immutable ON academy_module_versions;
CREATE TRIGGER academy_module_versions_immutable
    BEFORE UPDATE OR DELETE ON academy_module_versions
    FOR EACH ROW EXECUTE FUNCTION prevent_academy_mutation();

DROP TRIGGER IF EXISTS academy_assessments_immutable ON academy_assessments;
CREATE TRIGGER academy_assessments_immutable
    BEFORE UPDATE OR DELETE ON academy_assessments
    FOR EACH ROW EXECUTE FUNCTION prevent_academy_mutation();

DROP TRIGGER IF EXISTS academy_assessment_skills_immutable ON academy_assessment_skills;
CREATE TRIGGER academy_assessment_skills_immutable
    BEFORE UPDATE OR DELETE ON academy_assessment_skills
    FOR EACH ROW EXECUTE FUNCTION prevent_academy_mutation();

DROP TRIGGER IF EXISTS academy_assessment_questions_immutable ON academy_assessment_questions;
CREATE TRIGGER academy_assessment_questions_immutable
    BEFORE UPDATE OR DELETE ON academy_assessment_questions
    FOR EACH ROW EXECUTE FUNCTION prevent_academy_mutation();

DROP TRIGGER IF EXISTS academy_attempts_immutable ON academy_attempts;
CREATE TRIGGER academy_attempts_immutable
    BEFORE UPDATE OR DELETE ON academy_attempts
    FOR EACH ROW EXECUTE FUNCTION prevent_academy_mutation();
),
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    market_code text NOT NULL CHECK (market_code ~ '^[A-Z]{2,8} text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    assessment_id text NOT NULL,
    assessment_version bigint NOT NULL,
    attempt_number integer NOT NULL CHECK (attempt_number > 0),
    idempotency_key text NOT NULL CHECK (length(idempotency_key) BETWEEN 1 AND 120 AND idempotency_key = btrim(idempotency_key)),
    request_sha256 char(64) NOT NULL CHECK (request_sha256 ~ '^[0-9a-f]{64}$'),
    answer_sha256 char(64) NOT NULL CHECK (answer_sha256 ~ '^[0-9a-f]{64}$'),
    assessment_content_sha256 char(64) NOT NULL CHECK (assessment_content_sha256 ~ '^[0-9a-f]{64}$'),
    pass_threshold_basis_points integer NOT NULL CHECK (pass_threshold_basis_points BETWEEN 1 AND 10000),
    correct_count integer NOT NULL CHECK (correct_count >= 0),
    question_count integer NOT NULL CHECK (question_count BETWEEN 1 AND 100),
    score_basis_points integer NOT NULL CHECK (score_basis_points BETWEEN 0 AND 10000),
    passed boolean NOT NULL,
    submitted_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, professional_identity_id, idempotency_key),
    UNIQUE (tenant_id, professional_identity_id, assessment_id, assessment_version, attempt_number),
    FOREIGN KEY (tenant_id, assessment_id, assessment_version)
        REFERENCES academy_assessments(tenant_id, id, version) ON DELETE RESTRICT,
    CHECK (correct_count <= question_count),
    CHECK (score_basis_points = (correct_count * 10000 / question_count)),
    CHECK (passed = (score_basis_points >= pass_threshold_basis_points))
);

CREATE INDEX IF NOT EXISTS academy_attempts_professional_submitted_idx
    ON academy_attempts (tenant_id, professional_identity_id, submitted_at DESC);

CREATE INDEX IF NOT EXISTS academy_attempts_assessment_attempt_idx
    ON academy_attempts (tenant_id, assessment_id, assessment_version, professional_identity_id, attempt_number);

CREATE OR REPLACE FUNCTION prevent_academy_mutation()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    RAISE EXCEPTION '% is immutable; publish a new version instead', TG_TABLE_NAME;
END;
$$;

DROP TRIGGER IF EXISTS academy_modules_immutable ON academy_modules;
CREATE TRIGGER academy_modules_immutable
    BEFORE UPDATE OR DELETE ON academy_modules
    FOR EACH ROW EXECUTE FUNCTION prevent_academy_mutation();

DROP TRIGGER IF EXISTS academy_module_versions_immutable ON academy_module_versions;
CREATE TRIGGER academy_module_versions_immutable
    BEFORE UPDATE OR DELETE ON academy_module_versions
    FOR EACH ROW EXECUTE FUNCTION prevent_academy_mutation();

DROP TRIGGER IF EXISTS academy_assessments_immutable ON academy_assessments;
CREATE TRIGGER academy_assessments_immutable
    BEFORE UPDATE OR DELETE ON academy_assessments
    FOR EACH ROW EXECUTE FUNCTION prevent_academy_mutation();

DROP TRIGGER IF EXISTS academy_assessment_skills_immutable ON academy_assessment_skills;
CREATE TRIGGER academy_assessment_skills_immutable
    BEFORE UPDATE OR DELETE ON academy_assessment_skills
    FOR EACH ROW EXECUTE FUNCTION prevent_academy_mutation();

DROP TRIGGER IF EXISTS academy_assessment_questions_immutable ON academy_assessment_questions;
CREATE TRIGGER academy_assessment_questions_immutable
    BEFORE UPDATE OR DELETE ON academy_assessment_questions
    FOR EACH ROW EXECUTE FUNCTION prevent_academy_mutation();

DROP TRIGGER IF EXISTS academy_attempts_immutable ON academy_attempts;
CREATE TRIGGER academy_attempts_immutable
    BEFORE UPDATE OR DELETE ON academy_attempts
    FOR EACH ROW EXECUTE FUNCTION prevent_academy_mutation();
),
    locale text NOT NULL CHECK (locale ~ '^[a-z]{2,3}(-[A-Z]{2})? text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    assessment_id text NOT NULL,
    assessment_version bigint NOT NULL,
    attempt_number integer NOT NULL CHECK (attempt_number > 0),
    idempotency_key text NOT NULL CHECK (length(idempotency_key) BETWEEN 1 AND 120 AND idempotency_key = btrim(idempotency_key)),
    request_sha256 char(64) NOT NULL CHECK (request_sha256 ~ '^[0-9a-f]{64}$'),
    answer_sha256 char(64) NOT NULL CHECK (answer_sha256 ~ '^[0-9a-f]{64}$'),
    assessment_content_sha256 char(64) NOT NULL CHECK (assessment_content_sha256 ~ '^[0-9a-f]{64}$'),
    pass_threshold_basis_points integer NOT NULL CHECK (pass_threshold_basis_points BETWEEN 1 AND 10000),
    correct_count integer NOT NULL CHECK (correct_count >= 0),
    question_count integer NOT NULL CHECK (question_count BETWEEN 1 AND 100),
    score_basis_points integer NOT NULL CHECK (score_basis_points BETWEEN 0 AND 10000),
    passed boolean NOT NULL,
    submitted_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, professional_identity_id, idempotency_key),
    UNIQUE (tenant_id, professional_identity_id, assessment_id, assessment_version, attempt_number),
    FOREIGN KEY (tenant_id, assessment_id, assessment_version)
        REFERENCES academy_assessments(tenant_id, id, version) ON DELETE RESTRICT,
    CHECK (correct_count <= question_count),
    CHECK (score_basis_points = (correct_count * 10000 / question_count)),
    CHECK (passed = (score_basis_points >= pass_threshold_basis_points))
);

CREATE INDEX IF NOT EXISTS academy_attempts_professional_submitted_idx
    ON academy_attempts (tenant_id, professional_identity_id, submitted_at DESC);

CREATE INDEX IF NOT EXISTS academy_attempts_assessment_attempt_idx
    ON academy_attempts (tenant_id, assessment_id, assessment_version, professional_identity_id, attempt_number);

CREATE OR REPLACE FUNCTION prevent_academy_mutation()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    RAISE EXCEPTION '% is immutable; publish a new version instead', TG_TABLE_NAME;
END;
$$;

DROP TRIGGER IF EXISTS academy_modules_immutable ON academy_modules;
CREATE TRIGGER academy_modules_immutable
    BEFORE UPDATE OR DELETE ON academy_modules
    FOR EACH ROW EXECUTE FUNCTION prevent_academy_mutation();

DROP TRIGGER IF EXISTS academy_module_versions_immutable ON academy_module_versions;
CREATE TRIGGER academy_module_versions_immutable
    BEFORE UPDATE OR DELETE ON academy_module_versions
    FOR EACH ROW EXECUTE FUNCTION prevent_academy_mutation();

DROP TRIGGER IF EXISTS academy_assessments_immutable ON academy_assessments;
CREATE TRIGGER academy_assessments_immutable
    BEFORE UPDATE OR DELETE ON academy_assessments
    FOR EACH ROW EXECUTE FUNCTION prevent_academy_mutation();

DROP TRIGGER IF EXISTS academy_assessment_skills_immutable ON academy_assessment_skills;
CREATE TRIGGER academy_assessment_skills_immutable
    BEFORE UPDATE OR DELETE ON academy_assessment_skills
    FOR EACH ROW EXECUTE FUNCTION prevent_academy_mutation();

DROP TRIGGER IF EXISTS academy_assessment_questions_immutable ON academy_assessment_questions;
CREATE TRIGGER academy_assessment_questions_immutable
    BEFORE UPDATE OR DELETE ON academy_assessment_questions
    FOR EACH ROW EXECUTE FUNCTION prevent_academy_mutation();

DROP TRIGGER IF EXISTS academy_attempts_immutable ON academy_attempts;
CREATE TRIGGER academy_attempts_immutable
    BEFORE UPDATE OR DELETE ON academy_attempts
    FOR EACH ROW EXECUTE FUNCTION prevent_academy_mutation();
),
    professional_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    assessment_id text NOT NULL,
    assessment_version bigint NOT NULL,
    attempt_number integer NOT NULL CHECK (attempt_number > 0),
    idempotency_key text NOT NULL CHECK (length(idempotency_key) BETWEEN 1 AND 120 AND idempotency_key = btrim(idempotency_key)),
    request_sha256 char(64) NOT NULL CHECK (request_sha256 ~ '^[0-9a-f]{64}$'),
    answer_sha256 char(64) NOT NULL CHECK (answer_sha256 ~ '^[0-9a-f]{64}$'),
    assessment_content_sha256 char(64) NOT NULL CHECK (assessment_content_sha256 ~ '^[0-9a-f]{64}$'),
    pass_threshold_basis_points integer NOT NULL CHECK (pass_threshold_basis_points BETWEEN 1 AND 10000),
    correct_count integer NOT NULL CHECK (correct_count >= 0),
    question_count integer NOT NULL CHECK (question_count BETWEEN 1 AND 100),
    score_basis_points integer NOT NULL CHECK (score_basis_points BETWEEN 0 AND 10000),
    passed boolean NOT NULL,
    submitted_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, professional_identity_id, idempotency_key),
    UNIQUE (tenant_id, professional_identity_id, assessment_id, assessment_version, attempt_number),
    FOREIGN KEY (tenant_id, assessment_id, assessment_version)
        REFERENCES academy_assessments(tenant_id, id, version) ON DELETE RESTRICT,
    CHECK (correct_count <= question_count),
    CHECK (score_basis_points = (correct_count * 10000 / question_count)),
    CHECK (passed = (score_basis_points >= pass_threshold_basis_points))
);

CREATE INDEX IF NOT EXISTS academy_attempts_professional_submitted_idx
    ON academy_attempts (tenant_id, professional_identity_id, submitted_at DESC);

CREATE INDEX IF NOT EXISTS academy_attempts_assessment_attempt_idx
    ON academy_attempts (tenant_id, assessment_id, assessment_version, professional_identity_id, attempt_number);

CREATE OR REPLACE FUNCTION prevent_academy_mutation()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    RAISE EXCEPTION '% is immutable; publish a new version instead', TG_TABLE_NAME;
END;
$$;

DROP TRIGGER IF EXISTS academy_modules_immutable ON academy_modules;
CREATE TRIGGER academy_modules_immutable
    BEFORE UPDATE OR DELETE ON academy_modules
    FOR EACH ROW EXECUTE FUNCTION prevent_academy_mutation();

DROP TRIGGER IF EXISTS academy_module_versions_immutable ON academy_module_versions;
CREATE TRIGGER academy_module_versions_immutable
    BEFORE UPDATE OR DELETE ON academy_module_versions
    FOR EACH ROW EXECUTE FUNCTION prevent_academy_mutation();

DROP TRIGGER IF EXISTS academy_assessments_immutable ON academy_assessments;
CREATE TRIGGER academy_assessments_immutable
    BEFORE UPDATE OR DELETE ON academy_assessments
    FOR EACH ROW EXECUTE FUNCTION prevent_academy_mutation();

DROP TRIGGER IF EXISTS academy_assessment_skills_immutable ON academy_assessment_skills;
CREATE TRIGGER academy_assessment_skills_immutable
    BEFORE UPDATE OR DELETE ON academy_assessment_skills
    FOR EACH ROW EXECUTE FUNCTION prevent_academy_mutation();

DROP TRIGGER IF EXISTS academy_assessment_questions_immutable ON academy_assessment_questions;
CREATE TRIGGER academy_assessment_questions_immutable
    BEFORE UPDATE OR DELETE ON academy_assessment_questions
    FOR EACH ROW EXECUTE FUNCTION prevent_academy_mutation();

DROP TRIGGER IF EXISTS academy_attempts_immutable ON academy_attempts;
CREATE TRIGGER academy_attempts_immutable
    BEFORE UPDATE OR DELETE ON academy_attempts
    FOR EACH ROW EXECUTE FUNCTION prevent_academy_mutation();
