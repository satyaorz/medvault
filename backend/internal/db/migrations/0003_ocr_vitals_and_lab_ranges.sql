ALTER TABLE documents
    ADD COLUMN ocr_mode text NOT NULL DEFAULT 'standard' CHECK (ocr_mode IN ('standard', 'handwriting'));

ALTER TABLE extracted_items DROP CONSTRAINT extracted_items_kind_check;
ALTER TABLE extracted_items ADD CONSTRAINT extracted_items_kind_check
    CHECK (kind IN ('lab_result', 'vital_sign', 'medication', 'diagnosis', 'allergy', 'encounter'));

CREATE TABLE vital_signs (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    profile_id   uuid NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
    document_id  uuid NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
    item_id      uuid NOT NULL UNIQUE REFERENCES extracted_items(id) ON DELETE CASCADE,
    code         text NOT NULL CHECK (code IN ('blood_pressure', 'pulse', 'weight')),
    value        double precision NOT NULL,
    diastolic    double precision,
    measured_at  date,
    CHECK ((code = 'blood_pressure') = (diastolic IS NOT NULL))
);
CREATE INDEX vital_signs_profile_code_idx ON vital_signs (profile_id, code);

-- Older extractors stored assumed ranges in the same fields as printed ranges.
-- Preserve the old automatic interpretation for audit without treating it as
-- reported evidence. User-reviewed interpretations and measured values remain.
WITH archived AS (
    UPDATE extracted_items
    SET data = (data - ARRAY['reference_low', 'reference_high', 'flag']) || jsonb_build_object(
        'legacy_interpretation', jsonb_build_object(
            'reference_low', data->'reference_low', 'reference_high', data->'reference_high', 'flag', data->'flag'
        )
    )
    WHERE kind = 'lab_result' AND reviewed_by IS DISTINCT FROM 'user'
      AND (data->>'reference_low' IS NOT NULL OR data->>'reference_high' IS NOT NULL OR data->>'flag' IS NOT NULL)
    RETURNING id
)
UPDATE lab_results l SET reference_low = NULL, reference_high = NULL, flag = NULL
FROM archived a WHERE l.item_id = a.id;
