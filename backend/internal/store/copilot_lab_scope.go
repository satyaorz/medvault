package store

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const labMonth = `jan(?:uary)?|feb(?:ruary)?|mar(?:ch)?|apr(?:il)?|may|jun(?:e)?|jul(?:y)?|aug(?:ust)?|sep(?:t|tember)?|oct(?:ober)?|nov(?:ember)?|dec(?:ember)?`

// Questions are already lowercase with punctuation replaced by spaces.
var labDateMention = regexp.MustCompile(`\b((?:19|20)\d{2}) (\d{1,2}) (\d{1,2})\b|\b(\d{1,2}) (` + labMonth +
	`) ((?:19|20)\d{2})\b|\b(` + labMonth + `) (\d{1,2}) ((?:19|20)\d{2})\b|\b(` + labMonth + `) ((?:19|20)\d{2})\b|\b(\d{1,2}) (\d{1,2}) ((?:19|20)\d{2})\b|\b((?:19|20)\d{2})\b`)

type labDateScope struct{ date, relation string }

func (s labDateScope) matches(date string) bool {
	if date == "" {
		return false
	}
	switch s.relation {
	case "before":
		return date < s.date
	case "after":
		return date > s.date && !strings.HasPrefix(date, s.date)
	case "since":
		return date >= s.date
	default:
		return strings.HasPrefix(date, s.date)
	}
}

func (s labDateScope) label() string {
	return strings.TrimSpace(s.relation + " " + s.date)
}

func labDateScopes(question string, today time.Time) ([]labDateScope, bool) {
	var scopes []labDateScope
	seen := map[labDateScope]bool{}
	for _, span := range labDateMention.FindAllStringIndex(question, -1) {
		match := labDateMention.FindStringSubmatch(question[span[0]:span[1]])
		var scope labDateScope
		switch {
		case match[1] != "":
			month, _ := strconv.Atoi(match[2])
			day, _ := strconv.Atoi(match[3])
			scope.date = fmt.Sprintf("%s-%02d-%02d", match[1], month, day)
		case match[4] != "":
			month, _ := time.Parse("Jan", match[5][:3])
			day, _ := strconv.Atoi(match[4])
			scope.date = fmt.Sprintf("%s-%02d-%02d", match[6], month.Month(), day)
		case match[7] != "":
			month, _ := time.Parse("Jan", match[7][:3])
			day, _ := strconv.Atoi(match[8])
			scope.date = fmt.Sprintf("%s-%02d-%02d", match[9], month.Month(), day)
		case match[10] != "":
			month, _ := time.Parse("Jan", match[10][:3])
			scope.date = fmt.Sprintf("%s-%02d", match[11], month.Month())
		case match[12] != "":
			month, _ := strconv.Atoi(match[12])
			day, _ := strconv.Atoi(match[13])
			if month <= 12 && day <= 12 && month != day {
				return nil, false
			}
			if month > 12 {
				month, day = day, month
			}
			scope.date = fmt.Sprintf("%s-%02d-%02d", match[14], month, day)
		default:
			scope.date = match[15]
		}
		if len(scope.date) == len(time.DateOnly) && parseRecordDate(scope.date).IsZero() {
			return nil, false
		}
		before := strings.Fields(question[:span[0]])
		if len(before) > 0 {
			switch tail := before[len(before)-1]; tail {
			case "before", "after", "since":
				scope.relation = tail
			}
		}
		if !seen[scope] {
			seen[scope] = true
			scopes = append(scopes, scope)
		}
	}
	if len(scopes) == 0 {
		switch {
		case hasTerm(question, "last year"):
			scopes = append(scopes, labDateScope{date: strconv.Itoa(today.Year() - 1)})
		case hasTerm(question, "this year"):
			scopes = append(scopes, labDateScope{date: strconv.Itoa(today.Year())})
		}
	}
	return scopes, true
}

func mentionsLabRecords(question string) bool {
	return hasAnyTerm(question, "lab", "labs", "blood test", "blood tests", "blood results", "blood work", "bloodwork")
}

func vagueReadingQuestion(question string) bool {
	return hasAnyTerm(question, "is that normal", "is this normal", "is it normal", "was that normal", "was it normal",
		"is that okay", "is this okay", "is it okay", "is that ok", "is this ok", "is it ok", "is that bad", "is this bad",
		"is it bad", "is that serious", "is this serious", "is it serious", "are they serious",
		"what does that mean", "what does this mean", "what does it mean", "what does that tell me",
		"should i worry", "should i be worried", "should i be concerned", "anything off", "anything concerning", "what stands out",
		"before that", "earlier one") ||
		labDateMention.FindString(question) == question && question != "" ||
		((labDateMention.MatchString(question) || hasAnyTerm(question, "last year", "this year")) &&
			hasAnyTerm(question, "what about", "how about", "and in"))
}

func (r *recordSnapshot) scopedLabAnswer(question string, today time.Time) *CopilotAnswer {
	names := r.labMatches(question)
	if len(names) == 0 && !mentionsLabRecords(question) {
		return nil
	}
	scopes, valid := labDateScopes(question, today)
	if !valid {
		return clarifyLabDate()
	}
	if len(scopes) == 0 {
		return nil
	}
	return r.dateScopedLabs(question, scopes, names)
}

func clarifyLabDate() *CopilotAnswer {
	return &CopilotAnswer{RecordAnswer: true, Evidence: []CopilotEvidence{},
		Answer: "Which date did you mean? Write out the month or use YYYY-MM-DD."}
}

func (r *recordSnapshot) dateScopedLabs(question string, scopes []labDateScope, names map[string]string) *CopilotAnswer {
	type periodTest struct {
		Period     labDateScope
		Code, Unit string
	}
	latest := make(map[periodTest]LabPoint)
	found := make(map[labDateScope]bool)
	var points []LabPoint
	for _, point := range r.Labs {
		if _, match := names[point.code]; len(names) > 0 && !match {
			continue
		}
		for _, scope := range scopes {
			if scope.matches(point.MeasuredAt) {
				latest[periodTest{scope, point.code, valueOrEmpty(point.Unit)}] = point
				points = append(points, point)
				found[scope] = true
				break
			}
		}
	}
	if len(found) < len(scopes) {
		missing := []string{}
		for _, scope := range scopes {
			if !found[scope] {
				missing = append(missing, scope.label())
			}
		}
		out := r.answerWithLabPoints(points, asksSignificance(question))
		out.Answer = strings.TrimSpace(out.Answer + "\n\nI couldn’t find a confirmed lab reading for " + strings.Join(missing, " or ") + ".")
		return out
	}
	if comparesReadings(question) && len(scopes) > 1 {
		// Compare the latest reading per test in each requested period.
		selected := make(map[string]bool)
		for _, point := range latest {
			selected[point.ID] = true
		}
		filtered := *r
		filtered.Labs = nil
		for _, point := range points {
			if selected[point.ID] {
				filtered.Labs = append(filtered.Labs, point)
			}
		}
		return filtered.compareLabReadings(question)
	}
	sort.SliceStable(points, func(i, j int) bool { return points[i].MeasuredAt > points[j].MeasuredAt })
	return r.answerWithLabPoints(points, asksSignificance(question))
}

func (r *recordSnapshot) answerWithLabPoints(points []LabPoint, significance bool) *CopilotAnswer {
	out := &CopilotAnswer{RecordAnswer: true, Evidence: []CopilotEvidence{}, AskedSignificance: significance}
	var lines []string
	for i, p := range points[:min(len(points), copilotLimit)] {
		detail := labDescription(p) + " on " + p.MeasuredAt
		out.Evidence = append(out.Evidence, CopilotEvidence{Label: p.name, Detail: detail, Sources: []RecordSource{r.source(p.DocumentID, "")}})
		lines = append(lines, fmt.Sprintf("%s was %s. [%d]", p.name, detail, i+1))
	}
	out.Answer = strings.Join(lines, "\n")
	return out
}

func (r *recordSnapshot) answerVagueReading(question string, history []string, today time.Time) *CopilotAnswer {
	if !vagueReadingQuestion(question) || len(r.labMatches(question)) > 0 || len(mentionedVitals(question)) > 0 {
		return nil
	}
	scopes, valid := labDateScopes(question, today)
	if !valid {
		return clarifyLabDate()
	}
	for i := len(history) - 1; i >= 0; i-- {
		parts := splitCopilotQuestion(history[i])
		if len(parts) > 1 {
			break
		}
		prior := recordKey(parts[0])
		if asksForPreviousReading(prior) {
			break
		}
		names := r.labMatches(prior)
		if len(names) == 1 {
			dates, valid := labDateScopes(prior, today)
			if !valid && len(scopes) == 0 {
				return clarifyLabDate()
			}
			if asksForPreviousReading(question) {
				if comparesReadings(prior) {
					break
				}
				if len(dates) == 0 {
					return nil // Use the existing lookup when the reference is the latest reading.
				}
				if len(dates) > 1 {
					break
				}
				return r.labBeforeReference(question, names, dates)
			}
			if len(scopes) == 0 {
				scopes = dates
			}
			if len(scopes) == 1 || (len(scopes) > 1 && !comparesReadings(prior)) {
				return r.dateScopedLabs(question, scopes, names)
			}
			if len(scopes) > 1 || comparesReadings(prior) {
				break
			}
			for _, lab := range groupLabs(r.Labs) {
				if _, ok := names[lab.Code]; ok {
					return r.answerWithLabPoints([]LabPoint{lab.Latest}, asksSignificance(question))
				}
			}
		}
		if len(names) > 1 {
			break
		}
		if mentionsLabRecords(prior) && comparesReadings(prior) {
			if asksForPreviousReading(question) {
				break
			}
			return r.compareLabReadings(question)
		}
		codes := mentionedVitals(prior)
		if len(codes) == 1 {
			dates := scopes
			if len(dates) == 0 {
				var valid bool
				dates, valid = labDateScopes(prior, today)
				if !valid {
					return clarifyLabDate()
				}
			}
			if asksForPreviousReading(question) {
				if len(dates) > 0 {
					break
				}
				return nil // The existing vital history lookup can resolve the prior reading.
			}
			for _, vital := range r.Vitals {
				if vital.Code != codes[0] {
					continue
				}
				if len(dates) > 0 && !anyDateMatches(valueOrEmpty(vital.MeasuredAt), dates) {
					continue
				}
				detail := vital.displayValue()
				if vital.MeasuredAt != nil {
					detail += " on " + *vital.MeasuredAt
				}
				return &CopilotAnswer{
					Answer: vital.Label + " was recorded as " + detail + ". [1]", RecordAnswer: true,
					AskedSignificance: asksSignificance(question),
					Evidence:          []CopilotEvidence{{Label: vital.Label, Detail: detail, Sources: []RecordSource{vital.Source}}},
				}
			}
		}
		if !vagueReadingQuestion(prior) {
			break
		}
	}
	if hasAnyTerm(question, "anything off", "anything concerning", "what stands out") {
		return r.healthOverview(today)
	}
	return &CopilotAnswer{
		RecordAnswer: true, Evidence: []CopilotEvidence{},
		Answer: "Which reading are you asking about? Tell me the test name or report date, and I can show the recorded value and flag.",
	}
}

func (r *recordSnapshot) labBeforeReference(question string, names map[string]string, dates []labDateScope) *CopilotAnswer {
	var reference string
	for i := len(r.Labs) - 1; i >= 0; i-- {
		point := r.Labs[i]
		if _, matches := names[point.code]; !matches || point.MeasuredAt == "" {
			continue
		}
		if reference != "" && point.MeasuredAt < reference {
			return r.answerWithLabPoints([]LabPoint{point}, asksSignificance(question))
		}
		if reference == "" && (len(dates) == 0 || anyDateMatches(point.MeasuredAt, dates)) {
			reference = point.MeasuredAt
		}
	}
	return &CopilotAnswer{RecordAnswer: true, Evidence: []CopilotEvidence{},
		Answer: "I couldn’t find a confirmed reading before the one you asked about."}
}

func mentionedVitals(question string) []string {
	var codes []string
	for code, terms := range vitalQuestionTerms {
		if hasAnyTerm(question, terms...) {
			codes = append(codes, code)
		}
	}
	return codes
}

func anyDateMatches(date string, scopes []labDateScope) bool {
	for _, scope := range scopes {
		if scope.matches(date) {
			return true
		}
	}
	return false
}
