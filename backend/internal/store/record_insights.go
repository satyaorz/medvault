package store

import (
	"context"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

type RecordInsight struct {
	Kind    string         `json:"kind"`
	Label   string         `json:"label"`
	Detail  string         `json:"detail"`
	Date    string         `json:"date"`
	Sources []RecordSource `json:"sources"`
}

type RecordInsights struct {
	Changes   []RecordInsight `json:"changes"`
	Conflicts []RecordInsight `json:"conflicts"`
}

func (s *Store) Insights(ctx context.Context, userID, profileID string) (*RecordInsights, error) {
	tx, err := beginRecordRead(ctx, s.pool)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	profile, err := ownedRecordProfile(ctx, tx, userID, profileID)
	if err != nil {
		return nil, err
	}
	record, err := s.readRecord(ctx, tx, profile)
	if err != nil {
		return nil, err
	}
	return record.insights(), nil
}

func (r *recordSnapshot) insights() *RecordInsights {
	changes, stops := r.medicationChanges()
	changes = append(changes, stops...)
	changes = append(changes, r.labChanges()...)
	seen := map[string]bool{}
	for _, finding := range r.Findings {
		if finding.Kind != "diagnosis" || finding.Detail == "resolved" || seen[recordKey(finding.Name)] {
			continue
		}
		seen[recordKey(finding.Name)] = true
		changes = append(changes, newInsight("diagnosis_new", finding.Name, "First recorded diagnosis"+findingQualifier(finding.Detail)+".",
			r.source(finding.DocumentID, "")))
	}
	sortInsights(changes)
	conflicts := r.allergyConflicts()
	sortInsights(conflicts)
	return &RecordInsights{Changes: changes, Conflicts: conflicts}
}

func sortInsights(items []RecordInsight) {
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Date != items[j].Date {
			return items[i].Date > items[j].Date
		}
		if items[i].Kind != items[j].Kind {
			return items[i].Kind < items[j].Kind
		}
		return items[i].Label < items[j].Label
	})
}

func newInsight(kind, label, detail string, sources ...RecordSource) RecordInsight {
	date := ""
	for _, source := range sources {
		date = max(date, source.Date)
	}
	return RecordInsight{Kind: kind, Label: label, Detail: detail, Date: date, Sources: sources}
}

func findingQualifier(detail string) string {
	if detail == "" {
		return ""
	}
	return " (" + detail + ")"
}

func prescriptionLike(kind string) bool {
	return kind == "prescription" || kind == "discharge_summary"
}

func (r *recordSnapshot) medicationChanges() (changes, stops []RecordInsight) {
	changes, stops = []RecordInsight{}, []RecordInsight{}
	byDoc := map[string]map[string]MedEventRow{}
	byID := map[string]RecordSource{}
	for _, doc := range r.Documents {
		byID[doc.DocumentID] = doc.RecordSource
	}
	ambiguous := map[string]map[string]bool{}
	for _, item := range r.Medicines {
		docID, key := item.Event.DocumentID, item.CanonicalKey
		if byDoc[docID] == nil {
			byDoc[docID] = map[string]MedEventRow{}
			ambiguous[docID] = map[string]bool{}
		}
		previous, exists := byDoc[docID][key]
		if exists && medicationDescription(item.Event) != medicationDescription(previous.Event) {
			ambiguous[docID][key] = true
		}
		if !exists || item.Event.ID < previous.Event.ID {
			byDoc[docID][key] = item
		}
	}

	lastSeen := map[string]MedEventRow{}
	aliases := map[string]map[string]bool{}
	var previous recordDocument
	for _, doc := range r.Documents {
		current := byDoc[doc.DocumentID]
		stopQuotes := map[string]string{}
		if prescriptionLike(doc.Kind) {
			for key, item := range lastSeen {
				for _, statement := range doc.Statements {
					if stopDirective(statement, aliases[key]) {
						stopQuotes[key] = statement
						source := doc.RecordSource
						source.Quote = statement
						prior := byID[item.Event.DocumentID]
						stops = append(stops, newInsight("medication_stop_reported", item.GenericName, "A later document records a stop instruction.", source, prior))
						break
					}
				}
			}
		}
		for key, item := range current {
			before, seen := lastSeen[key]
			_, inPrevious := byDoc[previous.DocumentID][key]
			if _, stopped := stopQuotes[key]; stopped {
				continue
			}
			switch {
			case !seen:
				changes = append(changes, newInsight("medication_new", item.GenericName, strings.TrimSpace("First recorded mention. "+medicationDescription(item.Event)),
					doc.RecordSource))
			case prescriptionLike(doc.Kind) && !ambiguous[doc.DocumentID][key] &&
				!ambiguous[before.Event.DocumentID][key] && medicationChanged(before.Event, item.Event):
				changes = append(changes, newInsight("medication_changed", item.GenericName, medicationDescription(before.Event)+" → "+medicationDescription(item.Event),
					doc.RecordSource, byID[before.Event.DocumentID]))
			case prescriptionLike(doc.Kind) && previous.DocumentID != "" && !inPrevious && !previous.PendingMedications:
				changes = append(changes, newInsight("medication_returned", item.GenericName, "Listed again in a later prescription.",
					doc.RecordSource, previous.RecordSource))
			}
			if aliases[key] == nil {
				aliases[key] = map[string]bool{}
			}
			for _, name := range []string{item.GenericName, valueOrEmpty(item.Event.BrandName), valueOrEmpty(item.Event.NameOriginal)} {
				if alias := stopMedicationKey(name); alias != "" {
					aliases[key][alias] = true
				}
			}
			lastSeen[key] = item
		}
		// An empty extraction or one with pending medication items is insufficient evidence of omission.
		if !prescriptionLike(doc.Kind) || len(current) == 0 {
			continue
		}
		if previous.DocumentID != "" && !doc.PendingMedications && !previous.PendingMedications {
			for key, item := range byDoc[previous.DocumentID] {
				_, exists := current[key]
				_, stopped := stopQuotes[key]
				if !exists && !stopped && !courseEnded(item.Event, parseRecordDate(doc.Date)) {
					changes = append(changes, newInsight("medication_omitted", item.GenericName,
						"Absent from this later medication list. Confirm whether it was stopped.", doc.RecordSource, previous.RecordSource))
				}
			}
		}
		previous = doc
	}
	return changes, stops
}

var (
	stopPrefix     = regexp.MustCompile(`(?i)^(?:[-•]\s*|[0-9]+[.)]\s*)?(?:stop(?:ped)?|discontinue(?:d)?)\s+(?:taking\s+)?(?:the\s+)?([^:;]+)$`)
	stopSuffix     = regexp.MustCompile(`(?i)^(?:[-•]\s*|[0-9]+[.)]\s*)?(.+?)\s+(?:was\s+)?(?:stopped|discontinued)[. ]*$`)
	strengthSuffix = regexp.MustCompile(`(?i)\s+\d+(?:\.\d+)?\s*(?:mcg|mg|g|ml|units?)?\s*[. ]*$`)
)

func stopMedicationKey(name string) string {
	name = strings.Trim(strings.ToLower(name), " .")
	for _, prefix := range []string{"tablet ", "tab. ", "tab ", "capsule ", "cap. ", "cap "} {
		name = strings.TrimPrefix(name, prefix)
	}
	return recordKey(strengthSuffix.ReplaceAllString(name, ""))
}

func stopDirective(line string, aliases map[string]bool) bool {
	for _, re := range []*regexp.Regexp{stopPrefix, stopSuffix} {
		if parts := re.FindStringSubmatch(strings.TrimSpace(line)); len(parts) > 0 && aliases[stopMedicationKey(parts[1])] {
			return true
		}
	}
	return false
}

func medicationChanged(before, after MedicationEvent) bool {
	return (before.DoseValue != nil && after.DoseValue != nil && before.DoseUnit != nil && after.DoseUnit != nil &&
		(*before.DoseValue != *after.DoseValue || *before.DoseUnit != *after.DoseUnit)) ||
		differentKnown(before.FrequencyCode, after.FrequencyCode) ||
		differentKnown(before.Schedule, after.Schedule) ||
		differentKnown(before.Timing, after.Timing) ||
		differentKnown(before.Form, after.Form)
}

func differentKnown(a, b *string) bool {
	return a != nil && b != nil && *a != *b
}

func medicationDescription(event MedicationEvent) string {
	parts := []string{}
	if event.DoseValue != nil {
		parts = append(parts, withRecordUnit(*event.DoseValue, event.DoseUnit))
	}
	for _, detail := range []*string{event.Form, event.FrequencyCode, event.Schedule, event.Timing} {
		if v := valueOrEmpty(detail); v != "" {
			parts = append(parts, strings.ReplaceAll(v, "_", " "))
		}
	}
	return strings.Join(parts, " · ")
}

type labComparison struct {
	Earlier, Later LabPoint
}

func (c labComparison) noteworthy() bool {
	delta := math.Abs(*c.Later.Value - *c.Earlier.Value)
	return differentKnown(c.Earlier.Flag, c.Later.Flag) || delta/math.Max(math.Abs(*c.Earlier.Value), 1e-9) >= 0.10
}

func (r *recordSnapshot) labComparisons() []labComparison {
	var out []labComparison
	type readingKey struct{ Test, Unit, Date, DocumentID string }
	readings := map[readingKey]LabPoint{}
	for _, p := range r.Labs {
		if p.Value != nil {
			readings[readingKey{p.code, valueOrEmpty(p.Unit), p.MeasuredAt, p.DocumentID}] = p
		}
	}
	previous := map[string]LabPoint{}
	distinct := map[string]LabPoint{}
	for _, point := range r.Labs {
		key := point.code + "|" + valueOrEmpty(point.Unit)
		reading := readingKey{point.code, valueOrEmpty(point.Unit), point.MeasuredAt, point.DocumentID}
		if point.Value == nil || readings[reading].ID != point.ID {
			continue
		}
		prior, ok := previous[key]
		if ok && (point.DocumentID == prior.DocumentID || point.MeasuredAt == prior.MeasuredAt) {
			prior, ok = distinct[key]
		} else if ok {
			distinct[key] = prior
		}
		previous[key] = point
		if !ok || point.DocumentID == prior.DocumentID || point.MeasuredAt <= prior.MeasuredAt ||
			(point.Unit == nil && strings.HasPrefix(point.code, "raw:")) {
			continue
		}
		out = append(out, labComparison{Earlier: prior, Later: point})
	}
	return out
}

func (r *recordSnapshot) labChanges() []RecordInsight {
	out := []RecordInsight{}
	for _, c := range r.labComparisons() {
		// This threshold controls which changes to display, independently of clinical significance.
		if !c.noteworthy() {
			continue
		}
		prior, point := c.Earlier, c.Later
		note := labDescription(prior) + " → " + labDescription(point)
		change := newInsight("lab_movement", point.name, note, r.source(point.DocumentID, ""), r.source(prior.DocumentID, ""))
		change.Date = point.MeasuredAt
		out = append(out, change)
	}
	return out
}

func labDescription(p LabPoint) string {
	value := valueOrEmpty(p.ValueText)
	if p.Value != nil {
		value = withRecordUnit(*p.Value, p.Unit)
	}
	return value + findingQualifier(valueOrEmpty(p.Flag))
}

func withRecordUnit(value float64, unit *string) string {
	number := strconv.FormatFloat(value, 'f', -1, 64)
	switch u := valueOrEmpty(unit); u {
	case "":
		return number
	case "%":
		return number + u
	default:
		return number + " " + u
	}
}

var (
	allergyHeader  = regexp.MustCompile(`(?i)^(?:[-•]\s*)?(?:(drug|food)\s+)?allerg(?:y|ies)(?:\s+status)?\s*[:\-]\s*(.+)$`)
	noKnownAllergy = regexp.MustCompile(`(?i)^(?:[-•]\s*)?no\s+(?:known\s+)?(?:(drug|food)\s+)?allerg(?:y|ies)[. ]*$`)
	drugAllergen   = regexp.MustCompile(`\b(?:penicillin|amoxicillin|ampicillin|sulfa|sulfonamide|cephalosporin|aspirin|ibuprofen|paracetamol|nsaid|antibiotic)s?\b`)
	foodAllergen   = regexp.MustCompile(`\b(?:peanuts?|tree nuts?|milk|eggs?|shellfish|fish|soy|sesame|wheat)\b`)
)

func allergyDenial(s string) string {
	s = strings.TrimSpace(s)
	scope := ""
	header := allergyHeader.FindStringSubmatch(s)
	if parts := header; len(parts) > 0 {
		scope, s = strings.ToLower(parts[1]), parts[2]
	}
	if parts := noKnownAllergy.FindStringSubmatch(s); len(parts) > 0 {
		if reported := strings.ToLower(parts[1]); reported != "" {
			return reported
		}
		if scope != "" {
			return scope
		}
		return "all"
	}
	switch strings.ToLower(strings.Trim(s, ". ")) {
	case "nkda":
		return "drug"
	case "nkfa":
		return "food"
	case "nka":
		return "all"
	case "none", "nil", "negative":
		if scope != "" {
			return scope
		}
		if len(header) > 0 {
			return "all"
		}
	}
	return ""
}

func (r *recordSnapshot) positiveAllergy(f recordedFinding) bool {
	key := recordKey(f.Name)
	switch key {
	case "", "none", "nil", "unknown", "not known", "negative", "not reported", "not documented":
		return false
	}
	return f.Kind == "allergy" && allergyDenial(f.Name) == "" && allergyDenial(f.Quote) == ""
}

func (r *recordSnapshot) allergyScope(f recordedFinding) string {
	if parts := allergyHeader.FindStringSubmatch(f.Quote); len(parts) > 0 && parts[1] != "" {
		return strings.ToLower(parts[1])
	}
	key := recordKey(f.Name)
	if foodAllergen.MatchString(key) {
		return "food"
	}
	if drugAllergen.MatchString(key) {
		return "drug"
	}
	for _, m := range r.Medicines {
		if key == recordKey(m.GenericName) || key == recordKey(valueOrEmpty(m.Event.BrandName)) {
			return "drug"
		}
	}
	return ""
}

func (r *recordSnapshot) allergyConflicts() []RecordInsight {
	out := []RecordInsight{}
	type denial struct {
		Scope  string
		Source RecordSource
	}
	denials := []denial{}
	for i := len(r.Documents) - 1; i >= 0; i-- {
		doc := r.Documents[i]
		for _, line := range doc.Statements {
			if scope := allergyDenial(line); scope != "" {
				denials = append(denials, denial{Scope: scope, Source: r.source(doc.DocumentID, line)})
			}
		}
	}
	latest := map[string]recordedFinding{}
	for _, f := range r.Findings {
		if r.positiveAllergy(f) {
			latest[recordKey(f.Name)] = f
		}
	}
	for _, f := range latest {
		scope := r.allergyScope(f)
		for _, denial := range denials {
			if denial.Source.DocumentID == f.DocumentID {
				continue
			}
			if denial.Scope == "all" || denial.Scope == scope {
				out = append(out, newInsight("allergy_conflict", f.Name,
					"One document lists this allergy and another reports no known allergies in the same category.",
					r.source(f.DocumentID, f.Quote), denial.Source))
				break
			}
		}
	}
	return out
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r)
}
