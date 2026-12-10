package store

import (
	"context"
	"strconv"

	"github.com/jackc/pgx/v5"
)

type VitalReading struct {
	ID         string       `json:"id"`
	Code       string       `json:"code"`
	Label      string       `json:"label"`
	Value      float64      `json:"value"`
	Diastolic  *float64     `json:"diastolic"`
	Unit       string       `json:"unit"`
	MeasuredAt *string      `json:"measured_at"`
	Source     RecordSource `json:"source"`
}

var vitalLabels = map[string]string{"blood_pressure": "Blood pressure", "pulse": "Pulse", "weight": "Weight"}
var vitalUnits = map[string]string{"blood_pressure": "mmHg", "pulse": "bpm", "weight": "kg"}
var vitalQuestionTerms = map[string][]string{
	"blood_pressure": {"blood pressure", "bp", "systolic", "diastolic", "रक्तचाप", "రక్తపోటు"},
	"pulse":          {"heart rate", "pulse", "नाड़ी", "నాడి"},
	"weight":         {"weight", "weigh", "वजन", "బరువు"},
}

func (r VitalReading) displayValue() string {
	value := strconv.FormatFloat(r.Value, 'f', -1, 64)
	if r.Diastolic != nil {
		value += "/" + strconv.FormatFloat(*r.Diastolic, 'f', -1, 64)
	}
	return value + " " + r.Unit
}

func (s *Store) Vitals(ctx context.Context, userID, profileID string) ([]VitalReading, error) {
	tx, err := beginRecordRead(ctx, s.pool)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if err := s.checkProfileTx(ctx, tx, userID, profileID); err != nil {
		return nil, err
	}
	return vitalReadings(ctx, tx, profileID)
}

func vitalReadings(ctx context.Context, q recordQuerier, profileID string) ([]VitalReading, error) {
	rows, err := q.Query(ctx, `
		SELECT v.id::text, v.code, v.value, v.diastolic,
			to_char(coalesce(v.measured_at, d.doc_date), 'YYYY-MM-DD'),
			d.id::text, coalesce(nullif(btrim(d.title), ''), d.filename),
			to_char(`+effDate+`, 'YYYY-MM-DD'), coalesce(i.source_text, '')
		FROM vital_signs v JOIN documents d ON d.id = v.document_id
		JOIN extracted_items i ON i.id = v.item_id
		WHERE v.profile_id = $1
		ORDER BY coalesce(v.measured_at, d.doc_date) DESC NULLS LAST, d.created_at DESC, i.position, v.id`, profileID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (VitalReading, error) {
		var v VitalReading
		err := r.Scan(&v.ID, &v.Code, &v.Value, &v.Diastolic, &v.MeasuredAt,
			&v.Source.DocumentID, &v.Source.Title, &v.Source.Date, &v.Source.Quote)
		v.Label, v.Unit = vitalLabels[v.Code], vitalUnits[v.Code]
		return v, err
	})
}
