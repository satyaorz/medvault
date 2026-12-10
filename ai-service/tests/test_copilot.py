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
