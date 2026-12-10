package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"medvault/internal/extraction"
	"medvault/internal/store"
)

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
