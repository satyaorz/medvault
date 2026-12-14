package store

import (
	"context"
	"fmt"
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
	RecordAnswer        bool              `json:"-"`
}

func (s *Store) AskRecords(ctx context.Context, userID, profileID, question string, history ...string) (*CopilotAnswer, error) {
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
	questionKey = record.resolveReadingFollowUp(questionKey, history)
	answer := record.answerFromFacts(questionKey, s.Today())
	if answer.RecordAnswer || len(answer.Evidence) > 0 {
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

func asksForPreviousReading(question string) bool {
	return hasAnyTerm(question, "before that", "before the latest", "second most recent") ||
		(hasTerm(question, "previous") && !hasAnyTerm(question, "readings", "values", "results", "history"))
}

func (r *recordSnapshot) labMatches(question string) map[string]string {
	matches := map[string]string{}
	for _, lab := range r.Labs {
		for _, alias := range []string{lab.name, lab.code, valueOrEmpty(lab.TestNameOriginal)} {
			if hasTerm(question, recordKey(alias)) {
				matches[lab.code] = recordKey(lab.name)
			}
		}
	}
	return matches
}

func (r *recordSnapshot) resolveReadingFollowUp(question string, history []string) string {
	if !asksForPreviousReading(question) || len(queryKeywords(question, "before", "reading", "one", "second", "level", "most", "recent", "latest")) != 0 {
		return question
	}
	for i := len(history) - 1; i >= 0; i-- {
		prior := recordKey(history[i])
		subjects := r.labMatches(prior)
		for _, vital := range r.Vitals {
			if hasAnyTerm(prior, vitalQuestionTerms[vital.Code]...) {
				subjects[vital.Code] = recordKey(vital.Label)
			}
		}
		if len(subjects) > 1 {
			break
		}
		for _, subject := range subjects {
			return question + " " + subject
		}
	}
	return question
}

func (r *recordSnapshot) answerAllergyConflicts(question string) *CopilotAnswer {
	answer := &CopilotAnswer{RecordAnswer: true, Evidence: []CopilotEvidence{}}
	keywords := queryKeywords(question, "allergy", "allergies", "allergic", "conflicting", "conflict", "conflicts",
		"statement", "statements", "declaration", "declarations", "document", "documents", "explain", "summarize")
	lines := []string{}
	for _, conflict := range r.allergyConflicts() {
		if len(keywords) > 0 && !hasTerm(question, recordKey(conflict.Label)) {
			continue
		}
		answer.Evidence = append(answer.Evidence, CopilotEvidence{
			Label: conflict.Label, Detail: conflict.Detail, Sources: conflict.Sources,
		})
		entry := []string{}
		for _, source := range conflict.Sources {
			entry = append(entry, fmt.Sprintf("%s (%s): “%s”", source.Title, source.Date, source.Quote))
		}
		lines = append(lines, fmt.Sprintf("%s — %s [%d]", conflict.Label, strings.Join(entry, "; "), len(answer.Evidence)))
		if len(answer.Evidence) == copilotLimit {
			break
		}
	}
	answer.Answer = "I couldn’t find a matching allergy conflict in this profile’s records."
	if len(lines) > 0 {
		answer.Answer = "I found conflicting allergy statements:\n" + strings.Join(lines, "\n")
	}
	return answer
}

func readingHistoryAnswer(out *CopilotAnswer, previous bool) *CopilotAnswer {
	out.RecordAnswer = true
	out.Evidence = out.Evidence[:min(len(out.Evidence), copilotLimit)]
	if len(out.Evidence) == 0 {
		out.Answer = "I couldn’t find an earlier reading for this measurement."
		return out
	}
	lines := make([]string, 0, len(out.Evidence))
	for i := len(out.Evidence) - 1; i >= 0; i-- {
		item := out.Evidence[i]
		lines = append(lines, fmt.Sprintf("%s: %s [%d]", item.Label, item.Detail, i+1))
	}
	prefix := "Recorded readings"
	if previous {
		prefix = "Previous recorded reading"
	}
	out.Answer = prefix + ":\n" + strings.Join(lines, "\n")
	return out
}

func (r *recordSnapshot) answerFromFacts(question string, today time.Time) *CopilotAnswer {
	if hasAnyTerm(question, "conflict", "conflicts", "conflicting") {
		if hasAnyTerm(question, "allergy", "allergies", "allergic") {
			return r.answerAllergyConflicts(question)
		}
		for _, conflict := range r.allergyConflicts() {
			if hasTerm(question, recordKey(conflict.Label)) {
				return r.answerAllergyConflicts(question)
			}
		}
	}
	out := &CopilotAnswer{Answer: "Here’s what I found in your record.", Evidence: []CopilotEvidence{}}
	add := func(label, detail, docID string) {
		if source := r.source(docID, ""); source.DocumentID != "" {
			out.Evidence = append(out.Evidence, CopilotEvidence{Label: label, Detail: detail, Sources: []RecordSource{source}})
		}
	}
	previous := asksForPreviousReading(question)
	withHistory := previous || hasAnyTerm(question, "history", "previous", "earlier", "prior", "before", "past", "trend", "trends", "compare", "over time", "change", "changes", "changed")
	vitalTerms := []string{"vitals", "vital signs"}
	genericVitals := hasAnyTerm(question, vitalTerms...) && len(queryKeywords(question, "vital", "signs", "vitals")) == 0
	vitalCounts := map[string]int{}
	namedVital := false
	for _, reading := range r.Vitals {
		named := hasAnyTerm(question, vitalQuestionTerms[reading.Code]...)
		if !genericVitals && !named {
			continue
		}
		namedVital = namedVital || named
		vitalCounts[reading.Code]++
		count := vitalCounts[reading.Code]
		if (previous && count == 2) || (!previous && (withHistory || count == 1)) {
			detail := reading.displayValue()
			if reading.MeasuredAt != nil {
				detail += " · " + *reading.MeasuredAt
			}
			add(reading.Label, detail, reading.Source.DocumentID)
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
	labMatches := r.labMatches(question)
	latest := groupLabs(r.Labs)
	if withHistory && len(labMatches) > 0 {
		points := append([]LabPoint(nil), r.Labs...)
		sort.SliceStable(points, func(i, j int) bool { return points[i].MeasuredAt > points[j].MeasuredAt })
		labCounts := map[string]int{}
		for _, p := range points {
			if _, named := labMatches[p.code]; named {
				labCounts[p.code]++
				if previous && labCounts[p.code] != 2 {
					continue
				}
				add(p.name, labDescription(p)+" · "+p.MeasuredAt, p.DocumentID)
			}
		}
	} else {
		for _, lab := range latest {
			if _, named := labMatches[lab.Code]; (genericLabs && len(labMatches) == 0) || named {
				add(lab.Name, labDescription(lab.Latest)+" · "+lab.Latest.MeasuredAt, lab.Latest.DocumentID)
			}
		}
	}
	if withHistory && (len(labMatches) > 0 || namedVital) {
		return readingHistoryAnswer(out, previous)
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
