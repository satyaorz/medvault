package store

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type RecordSource struct {
	DocumentID string `json:"document_id"`
	Title      string `json:"title"`
	Date       string `json:"date"`
	Quote      string `json:"quote,omitempty"`
}

type recordDocument struct {
	RecordSource
	Kind               string
	PendingMedications bool
	Statements         []string
}

type recordedFinding struct {
	Kind, Name, Detail, DocumentID, Quote string
}

type recordSnapshot struct {
	Profile   *Profile
	Documents []recordDocument
	Sources   map[string]RecordSource
	Labs      []LabPoint
	Vitals    []VitalReading
	Medicines []MedEventRow
	Findings  []recordedFinding
	Upcoming  []Upcoming
}

func beginRecordRead(ctx context.Context, pool *pgxpool.Pool) (pgx.Tx, error) {
	return pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead})
}

func ownedRecordProfile(ctx context.Context, tx pgx.Tx, userID, profileID string) (*Profile, error) {
	return scanProfile(tx.QueryRow(ctx, `SELECT `+profileCols+` FROM profiles p WHERE p.id = $1 AND p.user_id = $2`, profileID, userID))
}

// The caller resolves ownership or a valid share in the same read transaction.
func (s *Store) readRecord(ctx context.Context, tx pgx.Tx, profile *Profile) (*recordSnapshot, error) {
	pid := profile.ID
	record := &recordSnapshot{Profile: profile, Sources: make(map[string]RecordSource)}
	var err error
	record.Documents, err = recordDocuments(ctx, tx, pid)
	if err != nil {
		return nil, err
	}
	for _, doc := range record.Documents {
		record.Sources[doc.DocumentID] = doc.RecordSource
	}
	if record.Labs, err = labPoints(ctx, tx, pid, ""); err != nil {
		return nil, err
	}
	if record.Vitals, err = vitalReadings(ctx, tx, pid); err != nil {
		return nil, err
	}
	if record.Medicines, err = medicationEvents(ctx, tx, pid); err != nil {
		return nil, err
	}
	if record.Findings, err = recordFindings(ctx, tx, pid); err != nil {
		return nil, err
	}
	if record.Upcoming, err = upcoming(ctx, tx, pid, s.Today(), 20); err != nil {
		return nil, err
	}
	return record, nil
}

func recordDocuments(ctx context.Context, q recordQuerier, pid string) ([]recordDocument, error) {
	rows, err := q.Query(ctx, `
		SELECT d.id::text, coalesce(nullif(btrim(d.title), ''), d.filename),
			to_char(`+effDate+`, 'YYYY-MM-DD'), d.doc_type,
			EXISTS (SELECT 1 FROM extracted_items i WHERE i.document_id = d.id
				AND i.kind = 'medication' AND i.status = 'needs_review'),
			ARRAY(SELECT btrim(line)
				FROM regexp_split_to_table(CASE WHEN d.ocr_method IS DISTINCT FROM 'handwriting' THEN d.ocr_text END, E'[\\r\\n]+') AS line
				WHERE length(line) <= 360 AND line ~* '(allerg|\mnk[adf]a?\M|\mstop(ped)?\M|\mdiscontinue(d)?\M)'
				LIMIT 60)
		FROM documents d WHERE d.profile_id = $1 AND d.status IN ('completed', 'needs_review')
		ORDER BY `+effDate+`, d.created_at, d.id`, pid)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (recordDocument, error) {
		var d recordDocument
		err := r.Scan(&d.DocumentID, &d.Title, &d.Date, &d.Kind, &d.PendingMedications, &d.Statements)
		return d, err
	})
}

func recordFindings(ctx context.Context, q recordQuerier, pid string) ([]recordedFinding, error) {
	rows, err := q.Query(ctx, `
		SELECT f.kind, f.name, f.detail, f.document_id::text, coalesce(i.source_text, '')
		FROM (
			SELECT 'diagnosis' AS kind, name, coalesce(status, '') AS detail, document_id, item_id FROM conditions WHERE profile_id = $1
			UNION ALL
			SELECT 'allergy', substance, coalesce(reaction, ''), document_id, item_id FROM allergies WHERE profile_id = $1
		) f
		JOIN documents d ON d.id = f.document_id JOIN extracted_items i ON i.id = f.item_id
		ORDER BY `+effDate+`, d.created_at, d.id, i.position, i.id`, pid)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (recordedFinding, error) {
		var f recordedFinding
		err := r.Scan(&f.Kind, &f.Name, &f.Detail, &f.DocumentID, &f.Quote)
		return f, err
	})
}

func (r *recordSnapshot) source(id, quote string) RecordSource {
	src := r.Sources[id]
	src.Quote = strings.TrimSpace(quote)
	return src
}

func recordKey(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !isWordRune(r)
	}), " ")
}

func valueOrEmpty(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func parseRecordDate(date string) time.Time {
	parsed, _ := time.Parse(time.DateOnly, date)
	return parsed
}
