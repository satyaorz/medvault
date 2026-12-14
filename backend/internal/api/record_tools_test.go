package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"medvault/internal/aiclient"
	"medvault/internal/api"
	"medvault/internal/extraction"
	"medvault/internal/store"
)

func TestCopilotModelUnavailableFallsBackToOwnedRecords(t *testing.T) {
	var calls atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer model.Close()

	e := newEnv(t, func(s *api.Server) { s.Copilot = aiclient.New(model.URL) })
	owner, outsider := e.client(t), e.client(t)
	pid := owner.register("copilot-owner@example.com")
	outsider.register("copilot-outsider@example.com")
	id := recordDocumentFixture(t, owner, pid, "lab_report", "2026-03-15", "HGB 12.4 g/dL", 42,
		recordFact(t, "lab_result", `{"test_name_original":"HGB","canonical_name":"Hemoglobin","canonical_code":"hemoglobin","value":12.4,"unit":"g/dL"}`, "HGB 12.4 g/dL"))
	path := "/api/profiles/" + pid + "/copilot"
	body := map[string]any{"question": "What is my latest HGB?", "history": []string{"Show lab results"}}
	expect(t, outsider.do("POST", path, body), http.StatusNotFound)
	if calls.Load() != 0 {
		t.Fatal("an unauthorized request reached the model")
	}
	result := owner.do("POST", path, body)
	expect(t, result, http.StatusOK)
	var reply struct {
		store.CopilotAnswer
		Model string
	}
	result.json(t, &reply)
	if calls.Load() == 0 || reply.Model != "" || len(reply.Evidence) != 1 ||
		reply.Evidence[0].Sources[0].DocumentID != id || !strings.Contains(reply.Evidence[0].Detail, "12.4 g/dL") {
		t.Fatalf("expected a sourced fallback answer, got %+v", reply)
	}
}

func TestCopilotFindsPrescriptionIssuersInsteadOfLabNumbers(t *testing.T) {
	var calls atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"text":"The facilities are listed in these documents. [1]","model":"local-test"}`))
	}))
	defer model.Close()

	e := newEnv(t, func(s *api.Server) { s.Copilot = aiclient.New(model.URL) })
	owner := e.client(t)
	pid := owner.register("copilot-issuers@example.com")
	path := "/api/profiles/" + pid + "/copilot"
	ask := func(question string) store.CopilotAnswer {
		t.Helper()
		response := owner.do("POST", path, map[string]string{"question": question})
		expect(t, response, http.StatusOK)
		var answer store.CopilotAnswer
		response.json(t, &answer)
		return answer
	}
	lab := recordDocumentFixture(t, owner, pid, "lab_report", "2026-02-17",
		"Facility: Unrelated Diagnostic Lab\nLab No. 26152301 Page 1\nLab No. 26152301 Page 2\nLab No. 26152301 Page 3\nLab No. 26152301 Page 4", 43)
	unknown := recordDocumentFixture(t, owner, pid, "prescription", "2026-02-18", "Dummy prescription report", 44)
	if _, err := testPool.Exec(context.Background(),
		"UPDATE documents SET source = 'Lab No. 26152301 Age 25 Years' WHERE id = $1", unknown); err != nil {
		t.Fatal(err)
	}

	question := "what were the labs i have received prescription from ?"
	if answer := ask(question); len(answer.Evidence) != 0 ||
		!strings.Contains(answer.Answer, "couldn’t identify an issuing facility") || calls.Load() != 0 {
		t.Fatalf("an unrelated report or ID was treated as an issuer: %+v", answer)
	}

	station := recordDocumentFixture(t, owner, pid, "prescription", "2026-02-19", "Clinic: Station Health", 45)
	recordDocumentFixture(t, owner, pid, "prescription", "2026-02-20", "Facility: Station Health", 46)
	northbridge := recordDocumentFixture(t, owner, pid, "prescription", "2026-02-21", "Prescription", 47)
	if _, err := testPool.Exec(context.Background(),
		"UPDATE documents SET source = 'Northbridge Clinic' WHERE id = $1", northbridge); err != nil {
		t.Fatal(err)
	}
	answer := ask(question)
	if len(answer.Evidence) != 2 || !strings.Contains(answer.Answer, "Station Health") ||
		!strings.Contains(answer.Answer, "Northbridge Clinic") || calls.Load() != 1 ||
		answer.Evidence[0].Sources[0].DocumentID != northbridge || answer.Evidence[1].Sources[0].DocumentID == station {
		t.Fatalf("expected named, deduplicated issuers despite a vague model response: %+v", answer)
	}
	excerpts := ask("Lab No 26152301")
	count := 0
	for _, evidence := range excerpts.Evidence {
		if evidence.Sources[0].DocumentID == lab {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("expected one OCR excerpt from the lab report, got %+v", excerpts)
	}
}

func TestCopilotComparesLabReadingsAndKeepsFollowUpContext(t *testing.T) {
	var calls atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var in struct {
			Evidence      []string `json:"evidence"`
			LabComparison bool     `json:"lab_comparison"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || r.URL.Path != "/copilot/answer" ||
			!in.LabComparison || len(in.Evidence) != 2 ||
			!strings.Contains(in.Evidence[0], "2025-08-17 0.51 mg/dL\n2026-08-05 1.37 mg/dL") ||
			!strings.Contains(in.Evidence[1], "2025-08-17 48 U/L\n2026-08-05 77 U/L") ||
			strings.Contains(strings.Join(in.Evidence, " "), "325127") {
			t.Errorf("expected only paired lab facts, got %s %+v (%v)", r.URL.Path, in, err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"text":"Your bilirubin increased from 0.51 to 1.37 mg/dL, and your ALT rose from 48 to 77 U/L. [1] [2]","model":"local-test"}`))
	}))
	defer model.Close()
	e := newEnv(t, func(s *api.Server) { s.Copilot = aiclient.New(model.URL) })
	owner := e.client(t)
	pid := owner.register("copilot-lab-comparison@example.com")
	path := "/api/profiles/" + pid + "/copilot"
	ask := func(question string, history ...string) struct {
		store.CopilotAnswer
		Model string
	} {
		t.Helper()
		r := owner.do("POST", path, map[string]any{"question": question, "history": history})
		expect(t, r, http.StatusOK)
		var answer struct {
			store.CopilotAnswer
			Model string
		}
		r.json(t, &answer)
		return answer
	}
	first := recordDocumentFixture(t, owner, pid, "lab_report", "2025-08-17", "Lab No: 325127\nALT 48 U/L\nBilirubin 0.51 mg/dL", 53,
		recordFact(t, "lab_result", `{"canonical_code":"alt","canonical_name":"ALT (SGPT)","value":48,"unit":"U/L","flag":"high"}`, "ALT 48 U/L"),
		recordFact(t, "lab_result", `{"canonical_code":"bilirubin_total","canonical_name":"Bilirubin (Total)","value":0.51,"unit":"mg/dL","flag":"normal"}`, "Bilirubin 0.51 mg/dL"))
	question := "what the major changes in the lab reports ?"
	if answer := ask(question); len(answer.Evidence) != 0 || !strings.Contains(answer.Answer, "two confirmed readings") || calls.Load() != 0 {
		t.Fatalf("a single report should not produce a comparison or send headers to the model: %+v", answer)
	}
	second := recordDocumentFixture(t, owner, pid, "lab_report", "2026-08-05", "Lab No: 814328\nALT 77 U/L\nBilirubin 1.37 mg/dL", 54,
		recordFact(t, "lab_result", `{"canonical_code":"alt","canonical_name":"ALT (SGPT)","value":77,"unit":"U/L","flag":"high"}`, "ALT 77 U/L"),
		recordFact(t, "lab_result", `{"canonical_code":"bilirubin_total","canonical_name":"Bilirubin (Total)","value":1.37,"unit":"mg/dL","flag":"high"}`, "Bilirubin 1.37 mg/dL"))
	answer := ask(question)
	if answer.Model != "local-test" || !strings.Contains(answer.Answer, "48 to 77 U/L") ||
		!strings.Contains(answer.Answer, "ALT (SGPT) was flagged high on both reports.") || len(answer.Evidence) != 2 ||
		answer.Evidence[0].Sources[0].DocumentID != first || answer.Evidence[0].Sources[1].DocumentID != second {
		t.Fatalf("expected a sourced comparison: %+v", answer)
	}
	followUp := ask("what reading changed? and are they serious ?", question)
	if followUp.Model != "local-test" || !strings.Contains(followUp.Answer, "0.51 to 1.37 mg/dL") ||
		!strings.Contains(followUp.Answer, "A clinician can assess") || calls.Load() != 2 {
		t.Fatalf("expected one grounded model answer per turn and a clinical boundary: %+v", followUp)
	}
}

func TestCopilotOverviewAndMultiPartQuestions(t *testing.T) {
	var calls atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var in struct {
			Evidence       []string `json:"evidence"`
			Overview       bool     `json:"record_overview"`
			EvidenceGroups [][]int  `json:"evidence_groups"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || r.URL.Path != "/copilot/answer" {
			t.Errorf("unexpected model request: %s (%v)", r.URL.Path, err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if in.Overview {
			if len(in.Evidence) != 2 || !strings.Contains(in.Evidence[0], "77 U/L") || strings.Contains(in.Evidence[0], "48 U/L") {
				t.Errorf("expected a current overview, got %+v", in.Evidence)
			}
			_, _ = w.Write([]byte(`{"text":"Your latest records list ALT at 77 U/L and a penicillin allergy. [1] [2]","model":"local-test"}`))
			return
		}
		if len(in.EvidenceGroups) != 2 || len(in.EvidenceGroups[0]) != 2 || len(in.EvidenceGroups[1]) != 1 ||
			len(in.Evidence) != 3 || !strings.Contains(in.Evidence[2], "Penicillin") {
			t.Errorf("expected both lab readings and allergy evidence, got %+v", in)
		}
		_, _ = w.Write([]byte(`{"text":"ALT rose from 48 to 77 U/L. A penicillin allergy is recorded. [1] [2] [3]","model":"local-test"}`))
	}))
	defer model.Close()
	e := newEnv(t, func(s *api.Server) { s.Copilot = aiclient.New(model.URL) })
	owner := e.client(t)
	pid := owner.register("copilot-overview@example.com")
	path := "/api/profiles/" + pid + "/copilot"
	ask := func(question string) struct {
		store.CopilotAnswer
		Model string
	} {
		t.Helper()
		r := owner.do("POST", path, map[string]any{"question": question, "history": []string{"Show my previous lab results"}})
		expect(t, r, http.StatusOK)
		var answer struct {
			store.CopilotAnswer
			Model string
		}
		r.json(t, &answer)
		return answer
	}
	if answer := ask("hows my health ?"); len(answer.Evidence) != 0 || calls.Load() != 0 || !strings.Contains(answer.Answer, "no confirmed findings") {
		t.Fatalf("an empty profile should not produce a health assessment: %+v", answer)
	}
	old := recordDocumentFixture(t, owner, pid, "lab_report", "2025-08-17", "ALT 48 U/L (high)", 63,
		recordFact(t, "lab_result", `{"canonical_code":"alt","canonical_name":"ALT (SGPT)","value":48,"unit":"U/L","flag":"high"}`, "ALT 48 U/L"))
	latest := recordDocumentFixture(t, owner, pid, "lab_report", "2026-08-05", "ALT 77 U/L (high)", 64,
		recordFact(t, "lab_result", `{"canonical_code":"alt","canonical_name":"ALT (SGPT)","value":77,"unit":"U/L","flag":"high"}`, "ALT 77 U/L"))
	allergy := recordDocumentFixture(t, owner, pid, "prescription", "2026-08-06", "Drug allergies: Penicillin", 65,
		recordFact(t, "allergy", `{"substance":"Penicillin","reaction":"rash"}`, "Drug allergies: Penicillin"))
	if answer := ask("hows my health ?"); answer.Model != "local-test" || !strings.Contains(answer.Answer, "marked high") ||
		!strings.Contains(answer.Answer, "A clinician can assess") || len(answer.Evidence) != 2 ||
		answer.Evidence[0].Sources[0].DocumentID != latest || answer.Evidence[1].Sources[0].DocumentID != allergy {
		t.Fatalf("overview omitted sourced readings or reported flags: %+v", answer)
	}
	answer := ask("Compare ALT between my reports and tell me whether a penicillin allergy is documented.")
	if answer.Model != "local-test" || len(answer.Evidence) != 3 || !strings.Contains(answer.Answer, "penicillin allergy") ||
		answer.Evidence[0].Sources[0].DocumentID != latest || answer.Evidence[1].Sources[0].DocumentID != old ||
		answer.Evidence[2].Sources[0].DocumentID != allergy || calls.Load() != 2 {
		t.Fatalf("multi-part answer omitted a requested fact or source: %+v", answer)
	}
}

func TestCopilotKeepsDatesAndResolvesVagueReadingQuestions(t *testing.T) {
	e := newEnv(t)
	owner := e.client(t)
	pid := owner.register("copilot-dates@example.com")
	old := recordDocumentFixture(t, owner, pid, "lab_report", "2025-08-17", "ALT 48 U/L (high)", 119,
		recordFact(t, "lab_result", `{"canonical_code":"alt","canonical_name":"ALT (SGPT)","value":48,"unit":"U/L","flag":"high"}`, "ALT 48 U/L"))
	latest := recordDocumentFixture(t, owner, pid, "lab_report", "2026-08-05", "ALT 77 U/L (high)", 120,
		recordFact(t, "lab_result", `{"canonical_code":"alt","canonical_name":"ALT (SGPT)","value":77,"unit":"U/L","flag":"high"}`, "ALT 77 U/L"))
	path := "/api/profiles/" + pid + "/copilot"
	ask := func(question string, history ...string) store.CopilotAnswer {
		t.Helper()
		r := owner.do("POST", path, map[string]any{"question": question, "history": history})
		expect(t, r, http.StatusOK)
		var answer store.CopilotAnswer
		r.json(t, &answer)
		return answer
	}
	for _, question := range []string{
		"What was ALT in 2025?", "What was ALT on August 17, 2025?", "What was ALT in August 2025?",
		"What was ALT on 2025-08-17?", "What was ALT on 17/08/2025?", "What was ALT before 2026?",
	} {
		if answer := ask(question); len(answer.Evidence) != 1 || answer.Evidence[0].Sources[0].DocumentID != old ||
			!strings.Contains(answer.Answer, "48 U/L") || strings.Contains(answer.Answer, "77 U/L") {
			t.Errorf("%q should only return the 2025 reading: %+v", question, answer)
		}
	}
	if answer := ask("What was ALT after 2025?"); len(answer.Evidence) != 1 || answer.Evidence[0].Sources[0].DocumentID != latest {
		t.Fatalf("the relative date should exclude the older report: %+v", answer)
	}
	if answer := ask("What was ALT on 05/08/2026?"); len(answer.Evidence) != 0 || !strings.Contains(answer.Answer, "Which date") {
		t.Fatalf("an ambiguous date should ask for the month rather than match only the year: %+v", answer)
	}
	if answer := ask("August 5, 2026", "What was ALT on 05/08/2026?"); len(answer.Evidence) != 1 ||
		answer.Evidence[0].Sources[0].DocumentID != latest {
		t.Fatalf("a date clarification should keep the original test: %+v", answer)
	}
	if answer := ask("What was ALT in 2024?"); len(answer.Evidence) != 0 || !strings.Contains(answer.Answer, "2024") {
		t.Fatalf("a missing period should not fall back to the latest value: %+v", answer)
	}
	if answer := ask("Compare ALT in 2024 and 2026"); len(answer.Evidence) != 1 || answer.Evidence[0].Sources[0].DocumentID != latest ||
		!strings.Contains(answer.Answer, "couldn’t find a confirmed lab reading for 2024") {
		t.Fatalf("a partial comparison should identify the missing period: %+v", answer)
	}
	if answer := ask("Was that normal?", "What was ALT in 2025?"); len(answer.Evidence) != 1 ||
		answer.Evidence[0].Sources[0].DocumentID != old || !strings.Contains(answer.Answer, "48 U/L (high)") {
		t.Fatalf("the follow-up should retain the earlier date and flag: %+v", answer)
	}
	if answer := ask("Is it serious?", "What was ALT in 2025?"); len(answer.Evidence) != 1 ||
		answer.Evidence[0].Sources[0].DocumentID != old || !strings.Contains(answer.Answer, "48 U/L (high)") {
		t.Fatalf("a severity follow-up should use the same dated reading: %+v", answer)
	}
	if answer := ask("What about before that?", "What was ALT in 2026?"); len(answer.Evidence) != 1 ||
		answer.Evidence[0].Sources[0].DocumentID != old {
		t.Fatalf("the prior reading should predate the reading in context: %+v", answer)
	}
	if answer := ask("What about before that?", "What was ALT in 2025?"); len(answer.Evidence) != 0 ||
		!strings.Contains(answer.Answer, "couldn’t find a confirmed reading before") {
		t.Fatalf("the earliest dated reading should have no prior reading: %+v", answer)
	}
	if answer := ask("Is this okay?"); len(answer.Evidence) != 0 || !strings.Contains(answer.Answer, "Which reading") {
		t.Fatalf("an ambiguous question should ask which reading to use: %+v", answer)
	}
}

func recordDocumentFixture(t *testing.T, c *client, pid, kind, date, text string, number int, facts ...store.NewItem) string {
	t.Helper()
	ctx := context.Background()
	r := c.upload(pid, kind+".pdf", pdfBytes(number), map[string]string{"doc_type": kind, "doc_date": date})
	expect(t, r, http.StatusAccepted)
	var doc struct{ Document store.Document }
	r.json(t, &doc)
	st := store.New(testPool)
	id := doc.Document.ID
	if err := st.SaveOCR(ctx, id, text, "text_layer", 1, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveExtraction(ctx, id, pid, store.ExtractionResult{Items: facts}); err != nil {
		t.Fatal(err)
	}
	return id
}

func recordFact(t *testing.T, kind, data, quote string) store.NewItem {
	t.Helper()
	value, cleaned, fields, err := extraction.Validate(kind, json.RawMessage(data), store.New(testPool).Today())
	if err != nil || len(fields) != 0 {
		t.Fatalf("invalid fixture data %q: %v %v", data, fields, err)
	}
	return store.NewItem{Kind: kind, Data: cleaned, Value: value, SourceText: &quote, Grounded: true, Confidence: 1, Accepted: true}
}

func TestRecordTools(t *testing.T) {
	e := newEnv(t)
	owner, outsider, visitor := e.client(t), e.client(t), e.client(t)
	pid := owner.register("record-tools@example.com")
	otherID := outsider.register("unrelated@example.com")
	path := "/api/profiles/" + pid
	first := recordDocumentFixture(t, owner, pid, "prescription", "2026-01-10",
		"Drug allergies: Penicillin\r\nAmlodipine 5 mg\r\nAtorvastatin 10 mg\r\nLosartan 25 mg", 20,
		recordFact(t, "allergy", `{"substance":"Penicillin","reaction":"Rash"}`, "Drug allergies: Penicillin"),
		recordFact(t, "medication", `{"name_original":"Amlodipine 5 mg","generic_name":"Amlodipine","dose_value":5,"dose_unit":"mg"}`, "Amlodipine 5 mg"),
		recordFact(t, "medication", `{"name_original":"Atorvastatin","generic_name":"Atorvastatin","dose_value":10,"dose_unit":"mg"}`, "Atorvastatin 10 mg"),
		recordFact(t, "medication", `{"name_original":"Losartan","generic_name":"Losartan","dose_value":25,"dose_unit":"mg"}`, "Losartan 25 mg"))
	second := recordDocumentFixture(t, owner, pid, "prescription", "2026-02-10",
		"No known allergies\nAmlodipine 10 mg\nStop taking Atorvastatin\nFacility: Northbridge Clinic", 21,
		recordFact(t, "medication", `{"name_original":"Amlodipine 10 mg","generic_name":"Amlodipine","dose_value":10,"dose_unit":"mg"}`, "Amlodipine 10 mg"),
		recordFact(t, "diagnosis", `{"name":"Hypertension","status":"active"}`, "Hypertension"))
	lab1 := recordDocumentFixture(t, owner, pid, "lab_report", "2026-02-15", "HGB 14.2 g/dL", 22,
		recordFact(t, "lab_result", `{"test_name_original":"HGB","canonical_name":"Hemoglobin","canonical_code":"hemoglobin","value":14.2,"unit":"g/dL","flag":"normal"}`, "HGB 14.2 g/dL"))
	lab2 := recordDocumentFixture(t, owner, pid, "lab_report", "2026-03-15", "HGB 124 g/L", 23,
		recordFact(t, "lab_result", `{"test_name_original":"HGB","canonical_name":"Hemoglobin","canonical_code":"hemoglobin","value":12.4,"unit":"g/dL","flag":"low"}`, "HGB 124 g/L"))
	recordDocumentFixture(t, outsider, otherID, "other", "2026-05-10", "Other facility: Caledon", 24)

	insightResponse := owner.do("GET", path+"/insights", nil)
	expect(t, insightResponse, http.StatusOK)
	var insights store.RecordInsights
	insightResponse.json(t, &insights)
	if len(insights.Conflicts) != 1 || insights.Conflicts[0].Sources[0].DocumentID != first ||
		insights.Conflicts[0].Sources[1].DocumentID != second {
		t.Fatalf("expected one sourced conflict, got %+v", insights.Conflicts)
	}
	for kind, label := range map[string]string{
		"medication_changed": "Amlodipine", "medication_stop_reported": "Atorvastatin",
		"medication_omitted": "Losartan", "lab_movement": "Hemoglobin", "diagnosis_new": "Hypertension",
	} {
		found := false
		for _, change := range insights.Changes {
			if change.Kind == kind && change.Label == label {
				found = true
				if kind == "lab_movement" && (change.Sources[0].DocumentID != lab2 || change.Sources[1].DocumentID != lab1) {
					t.Errorf("wrong lab evidence: %+v", change)
				}
			}
		}
		if !found {
			t.Errorf("missing %s for %s: %+v", kind, label, insights.Changes)
		}
	}
	expect(t, outsider.do("GET", path+"/insights", nil), http.StatusNotFound)
	expect(t, outsider.do("POST", path+"/copilot", map[string]string{"question": "What is my HGB?"}), http.StatusNotFound)

	medicationResponse := owner.do("GET", path+"/medications", nil)
	expect(t, medicationResponse, http.StatusOK)
	var medications store.MedicationList
	medicationResponse.json(t, &medications)
	foundStop := false
	for _, med := range medications.Past {
		if med.GenericName == "Atorvastatin" && med.Status == "stop_reported" && med.StopSource != nil &&
			med.StopSource.DocumentID == second && med.StopSource.Quote == "Stop taking Atorvastatin" {
			foundStop = true
		}
	}
	if !foundStop {
		t.Fatalf("expected medication history to link to the documented stop: %+v", medications.Past)
	}

	ask := func(question string) store.CopilotAnswer {
		t.Helper()
		r := owner.do("POST", path+"/copilot", map[string]string{"question": question})
		expect(t, r, http.StatusOK)
		var answer store.CopilotAnswer
		r.json(t, &answer)
		return answer
	}
	answer := ask("What is my latest HGB?")
	if len(answer.Evidence) != 1 || answer.Evidence[0].Sources[0].DocumentID != lab2 || !strings.Contains(answer.Evidence[0].Detail, "12.4 g/dL") {
		t.Fatalf("expected grounded latest HGB: %+v", answer)
	}
	answer = ask("What changed in my hemoglobin?")
	if len(answer.Evidence) != 2 ||
		!strings.Contains(answer.Evidence[0].Detail, "12.4 g/dL") || !strings.Contains(answer.Evidence[0].Detail, "2026-03-15") ||
		!strings.Contains(answer.Evidence[1].Detail, "14.2 g/dL") || !strings.Contains(answer.Evidence[1].Detail, "2026-02-15") {
		t.Fatalf("expected each comparison reading to carry its own date: %+v", answer)
	}
	r := owner.do("POST", path+"/copilot", map[string]any{
		"question": "What was the reading before that?",
		"history":  []string{"What is my latest HGB?"},
	})
	expect(t, r, http.StatusOK)
	r.json(t, &answer)
	if len(answer.Evidence) != 1 || answer.Evidence[0].Sources[0].DocumentID != lab1 ||
		!strings.Contains(answer.Answer, "14.2 g/dL (normal) · 2026-02-15 [1]") || strings.Contains(answer.Answer, "2026-03-15") {
		t.Fatalf("expected previous HGB from conversation history: %+v", answer)
	}
	answer = ask("Are there any conflicting allergy statements?")
	if len(answer.Evidence) != 1 || len(answer.Evidence[0].Sources) != 2 ||
		!strings.Contains(answer.Answer, "(2026-01-10): “Drug allergies: Penicillin”") ||
		!strings.Contains(answer.Answer, "(2026-02-10): “No known allergies”") {
		t.Fatalf("expected each allergy statement to carry the date of its source: %+v", answer)
	}
	answer = ask("What does the record say about Northbridge Clinic?")
	if len(answer.Evidence) != 1 || answer.Evidence[0].Sources[0].Quote != "Facility: Northbridge Clinic" ||
		answer.Evidence[0].Sources[0].DocumentID != second {
		t.Fatalf("expected a verbatim excerpt with its source: %+v", answer)
	}
	if result := ask("Caledon?"); len(result.Evidence) != 0 {
		t.Fatalf("cross-profile evidence: %+v", result)
	}

	summary := owner.do("GET", path+"/doctor-summary", nil)
	expect(t, summary, http.StatusOK)
	if !strings.Contains(string(summary.body), lab2) {
		t.Fatalf("private summary lacks source IDs: %s", summary.body)
	}
	expect(t, outsider.do("GET", path+"/doctor-summary", nil), http.StatusNotFound)
	expect(t, outsider.do("POST", path+"/summary-shares", map[string]int{"hours": 24}), http.StatusNotFound)
	expect(t, owner.do("POST", path+"/summary-shares", map[string]int{"hours": 1000}), http.StatusUnprocessableEntity)

	create := func() store.SummaryShare {
		t.Helper()
		r := owner.do("POST", path+"/summary-shares", map[string]int{"hours": 1})
		expect(t, r, http.StatusCreated)
		var share store.SummaryShare
		r.json(t, &share)
		if share.Token == "" || share.ExpiresAt.Sub(share.CreatedAt).Hours() != 1 {
			t.Fatalf("unexpected share response: %+v", share)
		}
		return share
	}
	open := func(token string) resp {
		return visitor.do("POST", "/api/shared-summary", map[string]string{"token": token})
	}
	share := create()
	list := owner.do("GET", path+"/summary-shares", nil)
	expect(t, list, http.StatusOK)
	if !strings.Contains(string(list.body), share.ID) || strings.Contains(string(list.body), share.Token) {
		t.Fatalf("share listing should expose metadata without secrets: %s", list.body)
	}
	public := open(share.Token)
	expect(t, public, http.StatusOK)
	if strings.Contains(string(public.body), "document_id") || strings.Contains(string(public.body), "ocr_text") ||
		public.header.Get("Cache-Control") != "no-store" || public.header.Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("unsafe public response: %s %v", public.body, public.header)
	}
	expect(t, outsider.do("DELETE", path+"/summary-shares/"+share.ID, nil), http.StatusNotFound)
	expect(t, owner.do("DELETE", path+"/summary-shares/"+share.ID, nil), http.StatusNoContent)
	expect(t, open(share.Token), http.StatusNotFound)
	expired := create()
	if _, err := testPool.Exec(context.Background(), `UPDATE doctor_summary_shares
		SET created_at = now() - interval '2 hours', expires_at = now() - interval '1 hour' WHERE id = $1`, expired.ID); err != nil {
		t.Fatal(err)
	}
	expect(t, open(expired.Token), http.StatusNotFound)

	expect(t, owner.do("DELETE", "/api/documents/"+second, nil), http.StatusNoContent)
	updated := owner.do("GET", path+"/insights", nil)
	expect(t, updated, http.StatusOK)
	updated.json(t, &insights)
	if len(insights.Conflicts) != 0 || strings.Contains(string(updated.body), second) {
		t.Fatalf("deleted sources are still cited: %s", updated.body)
	}
}

func TestHandwritingVitalsRequireReview(t *testing.T) {
	e := newEnv(t)
	owner, other := e.client(t), e.client(t)
	pid := owner.register("vitals@example.com")
	other.register("unrelated-vitals@example.com")
	path := "/api/profiles/" + pid

	expect(t, owner.upload(pid, "invalid.pdf", pdfBytes(49), map[string]string{"ocr_mode": "unchecked"}), http.StatusUnprocessableEntity)
	upload := owner.upload(pid, "prescription.pdf", pdfBytes(50), map[string]string{"ocr_mode": "handwriting", "doc_type": "prescription"})
	expect(t, upload, http.StatusAccepted)
	var saved struct{ Document store.Document }
	upload.json(t, &saved)
	if saved.Document.OCRMode != "handwriting" {
		t.Fatalf("unexpected OCR mode: %s", saved.Document.OCRMode)
	}
	docPath := "/api/documents/" + saved.Document.ID
	e.queue.drain(t)
	owner.do("GET", docPath, nil).json(t, &saved)
	doc := saved.Document
	if doc.Status != "needs_review" || doc.OCRMethod == nil || *doc.OCRMethod != "handwriting" ||
		doc.DocDate != nil || doc.Source != nil {
		t.Fatalf("handwriting must not auto-accept facts or inferred metadata: %+v", doc)
	}

	var vitals struct{ Readings []store.VitalReading }
	getVitals := func() {
		t.Helper()
		r := owner.do("GET", path+"/vitals", nil)
		expect(t, r, http.StatusOK)
		r.json(t, &vitals)
	}
	getVitals()
	if len(vitals.Readings) != 0 {
		t.Fatal("an unreviewed reading reached the profile")
	}
	copilot := owner.do("POST", path+"/copilot", map[string]string{"question": "handwriting excerpt"})
	expect(t, copilot, http.StatusOK)
	var evidence store.CopilotAnswer
	copilot.json(t, &evidence)
	if len(evidence.Evidence) > 0 {
		t.Fatal("the copilot returned an unverified handwriting excerpt")
	}
	expect(t, other.do("GET", path+"/vitals", nil), http.StatusNotFound)

	var review struct{ Items []store.Item }
	owner.do("GET", path+"/review", nil).json(t, &review)
	if len(review.Items) != 1 || review.Items[0].Kind != "vital_sign" ||
		!strings.Contains(strings.Join(review.Items[0].Issues, " "), "handwriting") {
		t.Fatalf("missing review item: %+v", review)
	}
	itemPath := "/api/items/" + review.Items[0].ID
	expect(t, owner.do("PATCH", itemPath, map[string]any{"action": "accept", "data": map[string]any{
		"code": "blood_pressure", "value": 120, "diastolic": 180,
	}}), http.StatusUnprocessableEntity)
	expect(t, owner.do("PATCH", itemPath, map[string]any{"action": "accept", "data": map[string]any{
		"code": "blood_pressure", "value": 120, "diastolic": 82, "measured_at": "2026-01-12",
	}}), http.StatusOK)
	getVitals()
	if len(vitals.Readings) != 1 || vitals.Readings[0].Source.DocumentID != doc.ID ||
		vitals.Readings[0].Diastolic == nil || *vitals.Readings[0].Diastolic != 82 {
		t.Fatalf("review correction was not materialized: %+v", vitals.Readings)
	}
	for _, section := range []string{"timeline", "doctor-summary"} {
		r := owner.do("GET", path+"/"+section, nil)
		expect(t, r, http.StatusOK)
		if !strings.Contains(string(r.body), "120/82 mmHg") {
			t.Errorf("reviewed vital missing from %s: %s", section, r.body)
		}
	}
	r := owner.do("POST", path+"/copilot", map[string]string{"question": "What was my blood pressure?"})
	expect(t, r, http.StatusOK)
	if !strings.Contains(string(r.body), "120/82 mmHg") {
		t.Errorf("copilot missed the accepted vital: %s", r.body)
	}
	expect(t, owner.do("PATCH", itemPath, map[string]any{"action": "reject"}), http.StatusOK)
	getVitals()
	if len(vitals.Readings) != 0 {
		t.Fatal("a rejected reading remains visible in the profile")
	}
}
