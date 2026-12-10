package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type SummaryFact struct {
	Label  string        `json:"label"`
	Detail string        `json:"detail,omitempty"`
	Date   string        `json:"date,omitempty"`
	Source *RecordSource `json:"source,omitempty"`
}

type SummarySection struct {
	Title string        `json:"title"`
	Facts []SummaryFact `json:"facts"`
	Total int           `json:"total"`
}

type DoctorSummary struct {
	Name        string           `json:"name"`
	DateOfBirth *string          `json:"date_of_birth"`
	AsOf        string           `json:"as_of"`
	Sections    []SummarySection `json:"sections"`
}

type SummaryShare struct {
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
	Token     string    `json:"token,omitempty"`
}

func (s *Store) DoctorSummary(ctx context.Context, userID, profileID string) (*DoctorSummary, error) {
	tx, err := beginRecordRead(ctx, s.pool)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	profile, err := ownedRecordProfile(ctx, tx, userID, profileID)
	if err != nil {
		return nil, err
	}
	return s.doctorSummary(ctx, tx, profile, false)
}

func (s *Store) doctorSummary(ctx context.Context, tx pgx.Tx, profile *Profile, shared bool) (*DoctorSummary, error) {
	record, err := s.readRecord(ctx, tx, profile)
	if err != nil {
		return nil, err
	}
	summary := &DoctorSummary{Name: profile.Name, DateOfBirth: profile.DateOfBirth, AsOf: s.Today().Format(time.DateOnly)}
	section := func(title string, limit int, facts []SummaryFact) {
		total := len(facts)
		if facts == nil {
			facts = []SummaryFact{}
		}
		summary.Sections = append(summary.Sections, SummarySection{Title: title, Facts: facts[:min(limit, total)], Total: total})
	}
	fact := func(label, detail, date, docID string) SummaryFact {
		out := SummaryFact{Label: label, Detail: detail, Date: date}
		if source := record.source(docID, ""); !shared && source.DocumentID != "" {
			out.Source = &source
		}
		return out
	}

	conflicts := []SummaryFact{}
	alerts := record.allergyConflicts()
	sortInsights(alerts)
	for _, alert := range alerts {
		conflicts = append(conflicts, fact(alert.Label, "Conflicting allergy declarations", alert.Date, alert.Sources[0].DocumentID))
	}
	section("Allergy conflicts", 3, conflicts)

	allergies, diagnoses := []SummaryFact{}, []SummaryFact{}
	for _, f := range record.latestFindings("allergy") {
		allergies = append(allergies, fact(f.Name, f.Detail, "", f.DocumentID))
	}
	section("Recorded allergies", 6, allergies)
	for _, f := range record.latestFindings("diagnosis") {
		if f.Detail != "resolved" {
			diagnoses = append(diagnoses, fact(f.Name, f.Detail, "", f.DocumentID))
		}
	}
	section("Recorded diagnoses", 5, diagnoses)

	medications := []SummaryFact{}
	medicationList := record.medicationList(s.Today())
	for _, m := range medicationList.Current {
		medications = append(medications, fact(m.GenericName, medicationDescription(m.Latest), "", m.Latest.DocumentID))
	}
	for _, m := range medicationList.Past {
		if m.StopSource != nil {
			medications = append(medications, fact(m.GenericName, "Stop instruction recorded", m.StopSource.Date, m.StopSource.DocumentID))
		}
	}
	section("Medication record", 6, medications)

	labs := []SummaryFact{}
	for _, lab := range groupLabs(record.Labs) {
		labs = append(labs, fact(lab.Name, labDescription(lab.Latest), lab.Latest.MeasuredAt, lab.Latest.DocumentID))
	}
	section("Latest lab results", 5, labs)

	vitals := []SummaryFact{}
	seenVital := map[string]bool{}
	for _, v := range record.Vitals {
		if !seenVital[v.Code] {
			vitals = append(vitals, fact(v.Label, v.displayValue(), valueOrEmpty(v.MeasuredAt), v.Source.DocumentID))
			seenVital[v.Code] = true
		}
	}
	if len(vitals) > 0 {
		section("Latest vital signs", 3, vitals)
	}

	followUps := []SummaryFact{}
	for _, u := range record.Upcoming {
		parts := []string{}
		for _, v := range []*string{u.Doctor, u.Facility, u.Notes} {
			if s := valueOrEmpty(v); s != "" {
				parts = append(parts, s)
			}
		}
		followUps = append(followUps, fact("Follow-up", strings.Join(parts, " · "), u.Date, u.DocumentID))
	}
	section("Upcoming follow-ups", 2, followUps)
	return summary, nil
}

func (r *recordSnapshot) latestFindings(kind string) []recordedFinding {
	seen := map[string]bool{}
	out := []recordedFinding{}
	for i := len(r.Findings) - 1; i >= 0; i-- {
		f := r.Findings[i]
		if f.Kind != kind || (kind == "allergy" && !r.positiveAllergy(f)) || seen[recordKey(f.Name)] {
			continue
		}
		seen[recordKey(f.Name)] = true
		out = append(out, f)
	}
	return out
}

func (r *recordSnapshot) medicationList(today time.Time) MedicationList {
	list := BuildMedications(r.Medicines, today)
	_, stops := r.medicationChanges()
	docOrder := map[string]int{}
	for i, d := range r.Documents {
		docOrder[d.DocumentID] = i
	}
	stoppedAt := map[string]RecordSource{}
	for _, stop := range stops {
		key := recordKey(stop.Label)
		stoppedAt[key] = stop.Sources[0]
	}
	result := MedicationList{Current: []Medication{}, Past: []Medication{}}
	for _, m := range append(list.Current, list.Past...) {
		if source, stopped := stoppedAt[recordKey(m.GenericName)]; stopped && docOrder[source.DocumentID] >= docOrder[m.Latest.DocumentID] {
			m.Status, m.StopSource = "stop_reported", &source
		}
		if m.Status == "active" {
			result.Current = append(result.Current, m)
		} else {
			result.Past = append(result.Past, m)
		}
	}
	return result
}

func scanSummaryShare(r pgx.Row) (SummaryShare, error) {
	var share SummaryShare
	err := r.Scan(&share.ID, &share.CreatedAt, &share.ExpiresAt)
	return share, err
}

// Share secrets are returned once. Only a digest and its expiry are persisted.
func (s *Store) CreateSummaryShare(ctx context.Context, userID, profileID string, hours int) (*SummaryShare, error) {
	if hours != 1 && hours != 24 && hours != 168 {
		return nil, &ValidationError{Problems: map[string]string{"hours": "choose 1, 24, or 168 hours"}}
	}
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return nil, err
	}
	digest := sha256.Sum256(secret)
	share, err := scanSummaryShare(s.pool.QueryRow(ctx, `
		INSERT INTO doctor_summary_shares (profile_id, token_hash, expires_at)
		SELECT id, $3, now() + make_interval(hours => $4) FROM profiles WHERE id = $1 AND user_id = $2
		RETURNING id::text, created_at, expires_at`, profileID, userID, digest[:], hours))
	if err != nil {
		return nil, notFound(err)
	}
	share.Token = base64.RawURLEncoding.EncodeToString(secret)
	return &share, nil
}

func (s *Store) SummaryShares(ctx context.Context, userID, profileID string) ([]SummaryShare, error) {
	if err := s.CheckProfile(ctx, userID, profileID); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT a.id::text, a.created_at, a.expires_at
		FROM doctor_summary_shares a JOIN profiles p ON p.id = a.profile_id
		WHERE p.id = $1 AND p.user_id = $2 AND a.revoked_at IS NULL AND a.expires_at > now()
		ORDER BY a.created_at DESC, a.id`, profileID, userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (SummaryShare, error) {
		return scanSummaryShare(r)
	})
}

func (s *Store) RevokeSummaryShare(ctx context.Context, userID, profileID, shareID string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE doctor_summary_shares a SET revoked_at = coalesce(a.revoked_at, now())
		FROM profiles p WHERE a.profile_id = p.id AND p.id = $1 AND p.user_id = $2 AND a.id = $3`, profileID, userID, shareID)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func (s *Store) SharedSummary(ctx context.Context, token string) (*DoctorSummary, error) {
	if len(token) != base64.RawURLEncoding.EncodedLen(32) {
		return nil, ErrNotFound
	}
	secret, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil {
		return nil, ErrNotFound
	}
	digest := sha256.Sum256(secret)
	tx, err := beginRecordRead(ctx, s.pool)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	profile, err := scanProfile(tx.QueryRow(ctx, `SELECT `+profileCols+`
		FROM profiles p JOIN doctor_summary_shares a ON a.profile_id = p.id
		WHERE a.token_hash = $1 AND a.revoked_at IS NULL AND a.expires_at > now()`, digest[:]))
	if err != nil {
		return nil, err
	}
	return s.doctorSummary(ctx, tx, profile, true)
}
