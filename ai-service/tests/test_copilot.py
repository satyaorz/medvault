import json

import httpx
import pytest
from fastapi.testclient import TestClient

from app import copilot
from app.extract.ollama import OllamaProvider
from app.main import app


@pytest.fixture
def local_model(monkeypatch):
    def configure(result):
        calls = []

        def respond(request):
            calls.append(json.loads(request.content))
            return httpx.Response(200, json={"message": {"content": json.dumps(result)}})

        monkeypatch.setenv("COPILOT_MODEL", "qwen2.5:1.5b")
        monkeypatch.setenv("LLM_PROVIDER", "rules")
        monkeypatch.setattr(copilot, "OllamaProvider", lambda settings, **kwargs: OllamaProvider(
            settings, transport=httpx.MockTransport(respond), **kwargs,
        ))
        return calls

    return configure


def test_copilot_rewrites_follow_up_with_previous_questions(local_model):
    calls = local_model({"text": "Show the earlier hemoglobin values."})
    result = TestClient(app).post("/copilot/rewrite", json={
        "question": "What about before that?",
        "history": ["What is my latest hemoglobin?"],
    })
    assert result.json() == {"text": "Show the earlier hemoglobin values.", "model": "qwen2.5:1.5b"}
    assert json.loads(calls[0]["messages"][-1]["content"])["history"] == ["What is my latest hemoglobin?"]
    assert calls[0]["model"] == "qwen2.5:1.5b"


@pytest.mark.parametrize(("text", "sources", "status"), [
    ("Hemoglobin was 12.4 g/dL on September 2, 2026.", [1], 200),
    ("Hemoglobin was 12.4 g/dL.", [2], 422),
    ("Hemoglobin was 10.4 g/dL.", [1], 422),
    ("Hemoglobin was 12.4 g/dL.", [], 422),
])
def test_copilot_validates_answer_against_evidence(local_model, text, sources, status):
    calls = local_model({"text": text, "sources": sources})
    result = TestClient(app).post("/copilot/answer", json={
        "question": "What is my latest hemoglobin?",
        "evidence": ["Hemoglobin\n12.4 g/dL · 2026-09-02"],
    })
    assert result.status_code == status
    assert json.loads(calls[0]["messages"][-1]["content"])["evidence"] == {
        "1": "Hemoglobin\n12.4 g/dL · 2026-09-02",
    }
    if status == 200:
        assert result.json()["text"] == text + " [1]"


@pytest.mark.parametrize(("category", "status"), [
    ("clarify", 200),
    ("missing", 200),
    ("Your eye exam was normal.", 422),
])
def test_copilot_replies_without_evidence_or_invented_facts(local_model, category, status):
    calls = local_model({"text": category})
    result = TestClient(app).post("/copilot/answer", json={
        "question": "Can you explain my result?",
        "evidence": [],
    })
    assert result.status_code == status
    assert json.loads(calls[0]["messages"][-1]["content"]) == {"question": "Can you explain my result?"}
    if status == 200:
        assert result.json() == {"text": copilot.NO_EVIDENCE_REPLIES[category], "model": "qwen2.5:1.5b"}


def test_copilot_orders_dated_evidence_without_changing_citations(local_model):
    calls = local_model({"text": "Your earlier hemoglobin result was 14.2 g/dL.", "sources": [1]})
    result = TestClient(app).post("/copilot/answer", json={
        "question": "What changed?",
        "search_question": "Compare my hemoglobin readings",
        "evidence": ["Hemoglobin 12.4 g/dL on 2026-09-02", "Hemoglobin 14.2 g/dL on 2026-01-12"],
    })
    assert result.json()["text"] == "Your earlier hemoglobin result was 14.2 g/dL. [2]"
    prompt = json.loads(calls[0]["messages"][-1]["content"])
    assert prompt["search_question"] == "Compare my hemoglobin readings"
    assert list(prompt["evidence"].values()) == [
        "Hemoglobin 14.2 g/dL on 2026-01-12",
        "Hemoglobin 12.4 g/dL on 2026-09-02",
    ]


@pytest.mark.parametrize(("text", "status"), [
    ("Your ALT rose from 48 U/L to 77 U/L.", 200),
    ("Your ALT rose from 48 U/L to 77 U/L and became high.", 422),
    ("Reports were dated 2025-08-17 and 2026-08-05.", 422),
    ("Your ALT was 77 U/L in the later report.", 422),
    ("Your ALT fell from 77 U/L to 48 U/L.", 422),
    ("ALT was 77 U/L on 2025-08-17 and 48 U/L on 2026-08-05.", 422),
    ("ALT was 48 U/L on 2025-08-17 and 77 U/L on 2026-08-05.", 200),
])
def test_lab_comparison_reply_requires_before_and_after_readings(local_model, text, status):
    calls = local_model({"text": text, "sources": [1]})
    result = TestClient(app).post("/copilot/answer", json={
        "question": "What reading changed? Are they serious?",
        "lab_comparison": True,
        "evidence": ["ALT (SGPT)\n2025-08-17 48 U/L\n2026-08-05 77 U/L"],
    })
    assert result.status_code == status
    assert calls[0]["messages"][0]["content"] == copilot.LAB_COMPARISON_PROMPT


@pytest.mark.parametrize(("sources", "status"), [([1], 200), ([], 422), ([2], 422)])
def test_health_overview_renders_only_selected_recorded_facts(local_model, sources, status):
    calls = local_model({"text": "You are in good health.", "sources": sources})
    result = TestClient(app).post("/copilot/answer", json={
        "question": "hows my health?", "record_overview": True,
        "evidence": ["ALT (SGPT)\n77 U/L · 2026-08-05"],
    })
    assert result.status_code == status
    assert calls[0]["messages"][0]["content"] == copilot.RECORD_OVERVIEW_PROMPT
    if status == 200:
        assert result.json()["text"] == "Here are the key findings in your confirmed records.\n\nALT (SGPT) was 77 U/L on 2026-08-05. [1]"


@pytest.mark.parametrize(("answer", "status"), [
    ({"part_1": "ALT changed from 48 to 77 U/L.", "part_2": "A penicillin allergy is documented."}, 200),
    ({"part_1": "ALT changed from 48 to 77 U/L."}, 422),
    ({"part_1": "ALT changed from 48 to 77 U/L.", "part_2": "Penicillin was prescribed on the 24th."}, 422),
])
def test_combined_reply_grounds_each_part_in_its_own_sources(local_model, answer, status):
    local_model(answer)
    result = TestClient(app).post("/copilot/answer", json={
        "question": "Compare ALT and tell me if a penicillin allergy is documented.",
        "evidence": ["ALT 48 U/L", "ALT 77 U/L", "Penicillin allergy"],
        "evidence_groups": [[1, 2], [3]],
    })
    assert result.status_code == status
    if status == 200:
        assert result.json()["text"] == "ALT changed from 48 to 77 U/L. [1] [2]\n\nA penicillin allergy is documented. [3]"
