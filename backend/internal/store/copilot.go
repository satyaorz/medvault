package store

import (
	"context"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

const copilotLimit = 8

type CopilotEvidence struct {
	Label   string         `json:"label"`
	Detail  string         `json:"detail,omitempty"`
	Sources []RecordSource `json:"sources"`
}

type CopilotAnswer struct {
	Answer              string            `json:"answer"`
	Evidence            []CopilotEvidence `json:"evidence"`
	PrescriptionIssuers bool              `json:"-"`
}

func (s *Store) AskRecords(ctx context.Context, userID, profileID, question string) (*CopilotAnswer, error) {
	question = strings.TrimSpace(question)
	if question == "" || utf8.RuneCountInString(question) > 500 {
		return nil, &ValidationError{Problems: map[string]string{"question": "enter a question of 1 to 500 characters"}}
	}
	tx, err := beginRecordRead(ctx, s.pool)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	profile, err := ownedRecordProfile(ctx, tx, userID, profileID)
	if err != nil {
		return nil, err
	}
	questionKey := recordKey(question)
	if asksForPrescriptionIssuers(questionKey) {
		return prescriptionIssuers(ctx, tx, profile.ID)
	}
	record, err := s.readRecord(ctx, tx, profile)
	if err != nil {
		return nil, err
	}
	answer := record.answerFromFacts(questionKey, s.Today())
	if len(answer.Evidence) > 0 {
		answer.Evidence = answer.Evidence[:min(len(answer.Evidence), copilotLimit)]
		return answer, nil
	}
	excerpts, err := recordExcerpts(ctx, tx, profileID, questionKey)
	if err != nil {
		return nil, err
	}
	if len(excerpts) == 0 {
		return &CopilotAnswer{Answer: "I couldn’t find matching evidence in this profile’s records.", Evidence: []CopilotEvidence{}}, nil
	}
	answer = &CopilotAnswer{Answer: "I found these related excerpts in your documents.", Evidence: []CopilotEvidence{}}
	for _, excerpt := range excerpts {
		answer.Evidence = append(answer.Evidence, CopilotEvidence{Label: excerpt.Title, Sources: []RecordSource{excerpt}})
	}
	return answer, nil
}

func hasTerm(question, term string) bool {
	return term != "" && strings.Contains(" "+question+" ", " "+term+" ")
}

func hasAnyTerm(question string, terms ...string) bool {
	for _, term := range terms {
		if hasTerm(question, term) {
			return true
		}
	}
	return false
}

var questionWords = func() map[string]bool {
	words := map[string]bool{}
	for _, word := range strings.Fields(`a about all am an and any are as at be been by can could did do does for from have has i
		in is it how last latest list me most my of on or our please recent record recorded records report reports
		say show tell than that the there these this to was were what when where which who with would you your
		changed changes changing compare currently current ever first history last over past previous results result time
		trend trends value values`) {
		words[word] = true
	}
	return words
}()

func queryKeywords(question string, labels ...string) []string {
	ignored := map[string]bool{}
	for _, label := range labels {
		ignored[label] = true
	}
	words := []string{}
	seen := map[string]bool{}
	for _, term := range strings.Fields(question) {
		if !ignored[term] && !questionWords[term] && !seen[term] {
			words = append(words, term)
			seen[term] = true
		}
	}
	return words
}

func (r *recordSnapshot) answerFromFacts(question string, today time.Time) *CopilotAnswer {
	out := &CopilotAnswer{Answer: "Here’s what I found in your record.", Evidence: []CopilotEvidence{}}
	add := func(label, detail, docID string) {
		if source := r.source(docID, ""); source.DocumentID != "" {
			out.Evidence = append(out.Evidence, CopilotEvidence{Label: label, Detail: detail, Sources: []RecordSource{source}})
		}
	}
	withHistory := hasAnyTerm(question, "history", "previous", "earlier", "prior", "before", "past", "trend", "trends", "compare", "over time", "change", "changes", "changed")
	vitalTerms := []string{"vitals", "vital signs"}
	genericVitals := hasAnyTerm(question, vitalTerms...) && len(queryKeywords(question, "vital", "signs", "vitals")) == 0
	seenVitals := map[string]bool{}
	for _, reading := range r.Vitals {
		if !genericVitals && !hasAnyTerm(question, vitalQuestionTerms[reading.Code]...) {
			continue
		}
		if withHistory || !seenVitals[reading.Code] {
			detail := reading.displayValue()
			if reading.MeasuredAt != nil {
				detail += " · " + *reading.MeasuredAt
			}
			add(reading.Label, detail, reading.Source.DocumentID)
			seenVitals[reading.Code] = true
		}
	}
	changes := hasAnyTerm(question, "changes", "changed", "stopped", "discontinued", "conflicts", "conflict")
	if changes {
		insights := r.insights()
		kindTerms := map[string][]string{
			"medication": {"medicine", "medicines", "medication", "medications", "prescription", "prescriptions", "stopped", "discontinued"},
			"lab":        {"lab", "labs", "test", "tests"},
			"diagnosis":  {"diagnosis", "diagnoses"},
			"allergy":    {"allergy", "allergies", "conflict", "conflicts"},
		}
		for _, insight := range append(insights.Conflicts, insights.Changes...) {
			named := hasTerm(question, recordKey(insight.Label))
			kind, _, _ := strings.Cut(insight.Kind, "_")
			// For a named lab, retrieve the dated readings below so each date stays with its value.
			if kind == "lab" && named {
				continue
			}
			terms := kindTerms[kind]
			if !named && len(queryKeywords(question, terms...)) > 0 {
				continue
			}
			if !named && !hasAnyTerm(question, terms...) && len(queryKeywords(question)) != 0 {
				continue
			}
			if hasAnyTerm(question, "stopped", "discontinued") && insight.Kind != "medication_stop_reported" {
				continue
			}
			out.Evidence = append(out.Evidence, CopilotEvidence{Label: insight.Label, Detail: insight.Detail, Sources: insight.Sources})
		}
		if len(out.Evidence) > 0 {
			out.Answer = "I found these changes and conflicts in your record."
			return out
		}
	}
	labTerms := []string{"lab", "labs", "test", "tests", "blood", "numbers"}
	genericLabs := hasAnyTerm(question, labTerms...) && len(queryKeywords(question, labTerms...)) == 0
	labMatches := map[string]bool{}
	for _, lab := range r.Labs {
		for _, candidate := range []string{lab.name, lab.code, valueOrEmpty(lab.TestNameOriginal)} {
			key := recordKey(candidate)
			if key != "" && hasTerm(question, key) {
				labMatches[lab.code] = true
			}
		}
	}
	latest := groupLabs(r.Labs)
	if withHistory && len(labMatches) > 0 {
		points := append([]LabPoint(nil), r.Labs...)
		sort.SliceStable(points, func(i, j int) bool { return points[i].MeasuredAt > points[j].MeasuredAt })
		for _, p := range points {
			if labMatches[p.code] {
				add(p.name, labDescription(p)+" · "+p.MeasuredAt, p.DocumentID)
			}
		}
	} else {
		for _, lab := range latest {
			if (genericLabs && len(labMatches) == 0) || labMatches[lab.Code] {
				add(lab.Name, labDescription(lab.Latest)+" · "+lab.Latest.MeasuredAt, lab.Latest.DocumentID)
			}
		}
	}

	medTerms := []string{"medicine", "medicines", "medication", "medications", "drug", "drugs", "taking", "take", "prescribed", "prescription", "prescriptions", "dose", "doses"}
	genericMeds := hasAnyTerm(question, medTerms...) && len(queryKeywords(question, medTerms...)) == 0
	wantsCurrent := hasAnyTerm(question, "current", "currently", "taking")
	list := r.medicationList(today)
	if genericMeds && !withHistory {
		for _, m := range list.Current {
			add(m.GenericName, medicationDescription(m.Latest)+" · "+m.Latest.PrescribedAt, m.Latest.DocumentID)
		}
	}
	if !genericMeds || withHistory {
		for _, m := range append(list.Current, list.Past...) {
			match := hasTerm(question, recordKey(m.GenericName))
			for _, event := range m.History {
				match = match || hasTerm(question, recordKey(valueOrEmpty(event.BrandName))) ||
					hasTerm(question, recordKey(valueOrEmpty(event.NameOriginal)))
			}
			if !match && !genericMeds {
				continue
			}
			if m.StopSource != nil {
				out.Evidence = append(out.Evidence, CopilotEvidence{
					Label: m.GenericName, Detail: "A later document records a stop instruction.",
					Sources: []RecordSource{*m.StopSource, r.source(m.Latest.DocumentID, "")},
				})
				if !withHistory {
					continue
				}
			}
			if wantsCurrent {
				if m.Status != "active" {
					add(m.GenericName, "Last recorded "+m.Latest.PrescribedAt+" · "+medicationDescription(m.Latest), m.Latest.DocumentID)
					continue
				}
				add(m.GenericName, "Recorded "+m.Latest.PrescribedAt+" · "+medicationDescription(m.Latest), m.Latest.DocumentID)
				continue
			}
			for _, event := range m.History {
				add(m.GenericName, medicationDescription(event)+" · "+event.PrescribedAt, event.DocumentID)
				if !withHistory {
					break
				}
			}
		}
	}
	for _, kind := range []string{"allergy", "diagnosis"} {
		terms := map[string][]string{
			"allergy":   {"allergy", "allergies", "allergic", "allergens", "known"},
			"diagnosis": {"diagnosis", "diagnoses", "diagnosed", "condition", "conditions", "medical"},
		}[kind]
		generic := hasAnyTerm(question, terms...) && len(queryKeywords(question, terms...)) == 0
		for _, f := range r.latestFindings(kind) {
			if generic || hasTerm(question, recordKey(f.Name)) {
				add(f.Name, f.Detail, f.DocumentID)
			}
		}
		if kind == "allergy" {
			for _, conflict := range r.allergyConflicts() {
				if generic || hasTerm(question, recordKey(conflict.Label)) {
					out.Evidence = append(out.Evidence, CopilotEvidence{Label: conflict.Label, Detail: conflict.Detail, Sources: conflict.Sources})
				}
			}
		}
	}
	if hasAnyTerm(question, "follow up", "followup", "appointment", "appointments") {
		for _, u := range r.Upcoming {
			parts := []string{u.Date}
			for _, text := range []*string{u.Doctor, u.Facility, u.Notes} {
				if detail := valueOrEmpty(text); detail != "" {
					parts = append(parts, detail)
				}
			}
			add("Follow-up", strings.Join(parts, " · "), u.DocumentID)
		}
	}
	return out
}

// Match only excerpts from this profile and rank them by full-text relevance and
// (when installed) pgvector cosine similarity. Excerpts are always verbatim OCR.
func recordExcerpts(ctx context.Context, tx pgx.Tx, profileID, question string) ([]RecordSource, error) {
	words := queryKeywords(question)
	if len(words) == 0 {
		return []RecordSource{}, nil
	}
	var vector bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'vector')").Scan(&vector); err != nil {
		return nil, err
	}
	score := "ts_rank_cd(excerpts.terms, q.match)"
	if vector {
		score += " + (1 - (medvault_lexeme_vector(excerpts.terms)::vector <=> medvault_lexeme_vector(q.terms)::vector))"
	}
	rows, err := tx.Query(ctx, `
		WITH q AS (
			SELECT to_tsquery('english', $2) AS match, to_tsvector('english', $3) AS terms
		), candidates AS (
			SELECT d.id::text AS id, coalesce(nullif(btrim(d.title), ''), d.filename) AS title,
				to_char(`+effDate+`, 'YYYY-MM-DD') AS date, d.ocr_text
			FROM documents d CROSS JOIN q
			WHERE d.profile_id = $1 AND d.status IN ('completed', 'needs_review')
				AND d.ocr_method IS DISTINCT FROM 'handwriting' AND d.search @@ q.match
			ORDER BY ts_rank_cd(d.search, q.match) DESC, d.created_at DESC, d.id
			LIMIT 30
		), excerpts AS (
			SELECT id, title, date, btrim(part[1]) AS quote, to_tsvector('english', part[1]) AS terms
			FROM candidates CROSS JOIN LATERAL regexp_matches(ocr_text, '[^\r\n]{1,240}', 'g') AS part
		), matched AS (
			SELECT id, title, date, quote, excerpts.terms,
				row_number() OVER (PARTITION BY id ORDER BY ts_rank_cd(excerpts.terms, q.match) DESC, quote) AS position
			FROM excerpts CROSS JOIN q WHERE excerpts.terms @@ q.match
			GROUP BY id, title, date, quote, excerpts.terms, q.match
		), ranked AS (
			SELECT id, title, date, quote, `+score+` AS score
			FROM (SELECT * FROM matched WHERE position <= 4) AS excerpts CROSS JOIN q
		)
		SELECT id, title, date, quote FROM (
			SELECT DISTINCT ON (id) id, title, date, quote, score
			FROM ranked ORDER BY id, score DESC, quote
		) AS best
		ORDER BY score DESC, date DESC, id, quote LIMIT 5`,
		profileID, strings.Join(words, " | "), strings.Join(words, " "))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (RecordSource, error) {
		var source RecordSource
		err := r.Scan(&source.DocumentID, &source.Title, &source.Date, &source.Quote)
		return source, err
	})
}
