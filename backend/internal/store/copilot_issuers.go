package store

import (
	"context"
	"regexp"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5"
)

func asksForPrescriptionIssuers(question string) bool {
	if !hasAnyTerm(question, "prescription", "prescriptions", "prescribed") {
		return false
	}
	return hasAnyTerm(question, "prescription sources", "prescription issuers", "who prescribed", "who issued",
		"who wrote", "from which", "from what", "where did i get", "where were my prescriptions", "where was my prescription",
		"where are my prescriptions from", "which clinic prescribed", "which facility prescribed") ||
		(hasAnyTerm(question, "from", "issued", "wrote") && hasAnyTerm(question,
			"which lab", "which labs", "what lab", "what labs", "which clinic", "which clinics", "what clinics", "the labs",
			"which hospital", "which hospitals", "what hospitals", "which facility", "which facilities", "which providers"))
}

var facilityLabel = regexp.MustCompile(`(?i)^\s*(?:facility(?: name)?|clinic(?: name)?|hospital(?: name)?|lab(?:oratory)? name|prescribing facility)\s*[:–-]\s*(.+)$`)

func prescriptionFacility(value string) string {
	value = strings.TrimSpace(value)
	if match := facilityLabel.FindStringSubmatch(value); len(match) > 0 {
		value = strings.TrimSpace(match[1])
	}
	key := recordKey(value)
	if strings.IndexFunc(key, unicode.IsLetter) < 0 {
		return ""
	}
	switch key {
	case "", "n a", "na", "unknown", "not available", "not provided", "none", "lab", "clinic", "hospital", "facility":
		return ""
	}
	if hasAnyTerm(key, "lab no", "lab number", "lab id", "laboratory no", "laboratory number", "report no",
		"report number", "sample id", "patient id", "patient age") ||
		hasAnyTerm(key, "pdf", "jpeg", "png", "webp") {
		return ""
	}
	return value
}

func prescriptionIssuers(ctx context.Context, tx pgx.Tx, profileID string) (*CopilotAnswer, error) {
	rows, err := tx.Query(ctx, `
		SELECT d.id::text, coalesce(nullif(btrim(d.title), ''), d.filename),
			to_char(`+effDate+`, 'YYYY-MM-DD'), coalesce(d.source, ''),
			CASE WHEN d.ocr_method IS DISTINCT FROM 'handwriting' THEN left(coalesce(d.ocr_text, ''), 1800) ELSE '' END
		FROM documents d
		WHERE d.profile_id = $1 AND d.doc_type = 'prescription' AND d.status IN ('completed', 'needs_review')
		ORDER BY `+effDate+` DESC, d.created_at DESC, d.id`, profileID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := &CopilotAnswer{
		Answer:              "I couldn’t identify an issuing facility in this profile’s prescriptions.",
		Evidence:            []CopilotEvidence{},
		PrescriptionIssuers: true,
	}
	var names []string
	seen := map[string]bool{}
	for len(names) < copilotLimit && rows.Next() {
		var source RecordSource
		var facility, header string
		if err := rows.Scan(&source.DocumentID, &source.Title, &source.Date, &facility, &header); err != nil {
			return nil, err
		}
		facility = prescriptionFacility(facility)
		if facility == "" {
			for _, line := range strings.FieldsFunc(header, func(r rune) bool { return r == '\n' || r == '\r' }) {
				if match := facilityLabel.FindStringSubmatch(line); len(match) > 0 {
					facility = prescriptionFacility(match[1])
					if facility != "" {
						source.Quote = strings.TrimSpace(line)
						break
					}
				}
			}
		}
		key := recordKey(facility)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		names = append(names, facility)
		out.Evidence = append(out.Evidence, CopilotEvidence{Label: facility, Detail: "Issuing facility listed on a prescription", Sources: []RecordSource{source}})
	}
	if len(names) == 1 {
		out.Answer = "Your prescription records list " + names[0] + " as an issuing facility."
	} else if len(names) > 1 {
		out.Answer = "The issuing facilities listed in your prescriptions are " + strings.Join(names, ", ") + "."
	}
	return out, rows.Err()
}
