CREATE TABLE doctor_summary_shares (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    profile_id  uuid NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
    token_hash  bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    created_at  timestamptz NOT NULL DEFAULT now(),
    expires_at  timestamptz NOT NULL,
    revoked_at  timestamptz,
    CHECK (expires_at > created_at)
);
CREATE INDEX doctor_summary_shares_active_idx
    ON doctor_summary_shares (profile_id, expires_at DESC) WHERE revoked_at IS NULL;

-- A deterministic, offline embedding of English lexemes. Each stem hashes to
-- one feature bin. Exact keyword matching still guards against hash collisions.
CREATE FUNCTION medvault_lexeme_vector(terms tsvector) RETURNS real[]
LANGUAGE sql IMMUTABLE PARALLEL SAFE STRICT AS $$
    WITH buckets AS (
        SELECT (get_byte(decode(md5(word), 'hex'), 0) * 4
                + get_byte(decode(md5(word), 'hex'), 1) % 4) AS bucket, count(*) AS weight
        FROM unnest(tsvector_to_array(terms)) AS word
        GROUP BY 1
    )
    SELECT array_agg(coalesce(weight, 0)::real ORDER BY bin)
    FROM generate_series(0, 1023) AS bin LEFT JOIN buckets ON buckets.bucket = bin
$$;
