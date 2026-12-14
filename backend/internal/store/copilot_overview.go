package store

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Keep ordinary lists such as "ALT and bilirubin" and contextual questions
// such as "what changed and are they serious?" as a single request.
var copilotClause = regexp.MustCompile(`(?i)(?:[;?]\s*(?:and\s+)?|\s*,?\s+and\s+)(?:also\s+)?(tell me|show me|list|compare|what|which|how|whether|do i have|is there|are there|who|when)\b`)

func splitCopilotQuestion(question string) []string {
	parts := []string{}
	start := 0
	for _, match := range copilotClause.FindAllStringSubmatchIndex(question, 2) {
		followUp := recordKey(question[match[2]:])
		if strings.HasPrefix(followUp, "which ") && hasAnyTerm(followUp, "which result", "which results", "which readings", "which of those", "which ones") {
			continue
		}
		if part := strings.TrimSpace(question[start:match[0]]); part != "" {
			parts = append(parts, part)
		}
		start = match[2]
	}
	return append(parts, strings.TrimSpace(question[start:]))
}

func combineCopilotAnswers(questions []string, answers []*CopilotAnswer) *CopilotAnswer {
	out := &CopilotAnswer{Evidence: []CopilotEvidence{}}
	paragraphs := make([]string, 0, len(answers))
	for i, answer := range answers {
		out.AskedSignificance = out.AskedSignificance || answer.AskedSignificance
		out.RecordOverview = out.RecordOverview || answer.RecordOverview
		if len(answer.Evidence) == 0 {
			out.RecordAnswer = true
			paragraphs = append(paragraphs, questions[i]+"\n"+answer.Answer)
			continue
		}
		group := []int{}
		lines := []string{}
		limit := min(len(answer.Evidence), copilotLimit-len(out.Evidence)-(len(answers)-i-1))
		for _, item := range answer.Evidence[:limit] {
			out.Evidence = append(out.Evidence, item)
			number := len(out.Evidence)
			group = append(group, number)
			parts := []string{item.Label}
			if item.Detail != "" {
				parts = append(parts, strings.ReplaceAll(item.Detail, "\n", " → "))
			} else if len(item.Sources) > 0 && item.Sources[0].Quote != "" {
				parts = append(parts, "“"+item.Sources[0].Quote+"”")
			}
			lines = append(lines, fmt.Sprintf("%s [%d]", strings.Join(parts, " · "), number))
		}
		out.EvidenceGroups = append(out.EvidenceGroups, group)
		paragraphs = append(paragraphs, questions[i]+"\n"+strings.Join(lines, "\n"))
	}
	out.Answer = strings.Join(paragraphs, "\n\n")
	return out
}

func asksForHealthOverview(question string) bool {
	return hasAnyTerm(question, "hows my health", "how s my health", "how is my health", "how healthy am i",
		"overall health", "health overview", "health summary", "summarize my health", "summarise my health",
		"summarize my records", "summarise my records", "overview of my records", "how am i doing")
}

func (r *recordSnapshot) healthOverview(today time.Time) *CopilotAnswer {
	out := &CopilotAnswer{RecordOverview: true, Evidence: []CopilotEvidence{}}
	var paragraphs, notes []string
	add := func(label, detail, docID, sentence string) int {
		out.Evidence = append(out.Evidence, CopilotEvidence{
			Label: label, Detail: detail, Sources: []RecordSource{r.source(docID, "")},
		})
		n := len(out.Evidence)
		paragraphs = append(paragraphs, fmt.Sprintf("%s [%d]", sentence, n))
		return n
	}
	labs := groupLabs(r.Labs)
	if len(labs) > 0 {
		latestDate := labs[0].Latest.MeasuredAt
		sameDate := 0
		for sameDate < len(labs) && labs[sameDate].Latest.MeasuredAt == latestDate {
			sameDate++
		}
		labs = labs[:sameDate]
		sort.SliceStable(labs, func(i, j int) bool {
			flagged := func(test LabTest) bool {
				return flagOutsideRange(test.Latest.Flag)
			}
			return flagged(labs[i]) && !flagged(labs[j])
		})
		paragraphs = append(paragraphs, "Your latest confirmed lab results are dated "+latestDate+".")
		for _, lab := range labs[:min(4, len(labs))] {
			p := lab.Latest
			detail := labDescription(p)
			n := add(lab.Name, detail+" · "+latestDate, p.DocumentID, lab.Name+" was "+detail+".")
			if flagOutsideRange(p.Flag) {
				notes = append(notes, fmt.Sprintf("%s was marked %s. [%d]", lab.Name, *p.Flag, n))
			}
			// The app adds the recorded flags after the model summarizes the measurements.
			out.Evidence[n-1].ModelDetail = strings.TrimSuffix(detail, findingQualifier(valueOrEmpty(p.Flag))) + " · " + latestDate
		}
	}
	if len(r.Vitals) > 0 {
		v := r.Vitals[0]
		value := v.displayValue()
		if date := valueOrEmpty(v.MeasuredAt); date != "" {
			value += " on " + date
		}
		add(v.Label, value, v.Source.DocumentID, "Your recorded "+strings.ToLower(v.Label)+" was "+value+".")
	}
	if allergies := r.latestFindings("allergy"); len(allergies) > 0 {
		allergy := allergies[0]
		add(allergy.Name, "Recorded allergy"+findingQualifier(allergy.Detail), allergy.DocumentID, "The records list a "+allergy.Name+" allergy.")
	}
	for _, dx := range r.latestFindings("diagnosis") {
		if dx.Detail == "resolved" {
			continue
		}
		add(dx.Name, "Recorded diagnosis"+findingQualifier(dx.Detail), dx.DocumentID, "A document lists "+dx.Name+findingQualifier(dx.Detail)+".")
		break
	}
	if meds := r.medicationList(today).Current; len(meds) > 0 {
		med := meds[0]
		add(med.GenericName, "Recorded medication · "+med.Latest.PrescribedAt, med.Latest.DocumentID, "The medication record lists "+med.GenericName+".")
	}
	if len(out.Evidence) == 0 {
		out.RecordAnswer = true
		out.Answer = "There are no confirmed findings in this profile to summarize yet."
		return out
	}
	out.Answer = strings.Join(paragraphs, " ")
	out.ComparisonFlags = strings.Join(notes, " ")
	return out
}

func flagOutsideRange(flag *string) bool {
	return flag != nil && (*flag == "high" || *flag == "low")
}
