import io
import json

import httpx
import pymupdf
import pytest
from fastapi.testclient import TestClient
from PIL import Image, ImageDraw, ImageFont

from app.main import app
from app.ocr import UnsupportedFileType, run_ocr, sniff_type
from tests.conftest import LAB_REPORT, PRESCRIPTION

client = TestClient(app)


def _text_pdf(lines: list[str]) -> bytes:
    doc = pymupdf.open()
    page = doc.new_page()
    y = 60
    for line in lines:
        x = 50
        for cell in line.split("  "):  # double space → next column
            page.insert_text((x, y), cell, fontsize=10)
            x += 150
        y += 16
    data = doc.tobytes()
    doc.close()
    return data


def _image_png(lines: list[str], rotate: float = 0.0) -> bytes:
    img = Image.new("L", (1700, 120 + 70 * len(lines)), 255)
    draw = ImageDraw.Draw(img)
    try:
        font = ImageFont.truetype("DejaVuSans.ttf", 40)
    except OSError:
        font = ImageFont.load_default(size=40)
    for i, line in enumerate(lines):
        draw.text((60, 60 + 70 * i), line, fill=0, font=font)
    if rotate:
        img = img.rotate(rotate, expand=True, fillcolor=255)
    buf = io.BytesIO()
    img.save(buf, format="PNG")
    return buf.getvalue()


def test_sniff_type():
    assert sniff_type(b"%PDF-1.7 ...") == "pdf"
    assert sniff_type(b"\x89PNG\r\n\x1a\n....") == "png"
    assert sniff_type(b"\xff\xd8\xff\xe0") == "jpeg"
    with pytest.raises(UnsupportedFileType):
        sniff_type(b"PK\x03\x04 zip")


def test_text_layer_pdf_keeps_table_rows_on_one_line():
    pdf = _text_pdf(["Hemoglobin  13.5  g/dL  13.0 - 17.0", "Platelet Count  250  10^3/uL  150 - 410",
                     "Reported On: 21/05/2026 and some more words to pass the threshold"])
    result = run_ocr(pdf)
    assert result.method == "text_layer" and result.mean_confidence == 1.0
    assert "Hemoglobin  13.5  g/dL  13.0 - 17.0" in result.text


def test_image_ocr_with_tesseract_and_deskew():
    png = _image_png(["Hemoglobin 13.5 g/dL 13.0 - 17.0", "Serum Creatinine 1.1 mg/dL 0.7 - 1.3"], rotate=1.5)
    result = run_ocr(png)
    assert result.method == "tesseract"
    assert result.mean_confidence > 0.7
    text = result.text.lower()
    assert "hemoglobin" in text and "creatinine" in text
    # each table row should survive as one line after deskew
    assert any("hemoglobin" in line and "13.5" in line for line in text.splitlines())


def test_scanned_pdf_falls_back_to_tesseract():
    doc = pymupdf.open()
    page = doc.new_page()
    page.insert_image(page.rect, stream=_image_png(["Total Cholesterol 182 mg/dL < 200"]))
    result = run_ocr(doc.tobytes())
    assert result.method == "tesseract"
    assert "cholesterol" in result.text.lower()


# ------------------------------------------------------------------------- API


def test_health_reports_rules_provider():
    response = client.get("/health")
    assert response.status_code == 200
    assert response.json() == {"status": "ok", "llm": {"provider": "rules", "model": None, "available": True}}


def test_ocr_endpoint_rejects_unsupported_type():
    response = client.post("/ocr", files={"file": ("notes.txt", b"hello world", "text/plain")})
    assert response.status_code == 415


def test_ocr_endpoint_rejects_corrupt_pdf():
    response = client.post("/ocr", files={"file": ("broken.pdf", b"%PDF-1.4 garbage", "application/pdf")})
    assert response.status_code == 422


def test_ocr_endpoint_contract():
    pdf = _text_pdf(["CITYCARE DIAGNOSTICS", "Hemoglobin  13.5  g/dL  13.0 - 17.0", "Reported On: 21/05/2026"])
    body = client.post("/ocr", files={"file": ("r.pdf", pdf, "application/pdf")}).json()
    assert set(body) == {"text", "page_count", "method", "mean_confidence", "pages"}
    assert body["page_count"] == 1
    assert set(body["pages"][0]) == {"page", "text", "method", "confidence"}


def test_classify_endpoint():
    body = client.post("/classify", json={"text": LAB_REPORT}).json()
    assert body["doc_type"] == "lab_report" and body["method"] == "rules"
    assert set(body["scores"]) == {"prescription", "lab_report", "discharge_summary", "other"}


def test_extract_endpoint_contract():
    body = client.post("/extract", json={"text": PRESCRIPTION, "doc_type": "prescription"}).json()
    assert set(body) == {"doc_type", "provider", "model", "document", "items"}
    assert body["provider"] == "rules"
    assert set(body["document"]) == {"date", "facility", "doctor", "patient_name"}
    kinds = {item["kind"] for item in body["items"]}
    assert {"medication", "diagnosis", "allergy", "encounter"} <= kinds
    med = next(item for item in body["items"] if item["kind"] == "medication")
    assert set(med["data"]) == {"name_original", "generic_name", "brand_name", "canonical_key", "form", "dose_value",
                                "dose_unit", "frequency_code", "times_per_day", "schedule", "timing", "duration_days",
                                "instructions"}
    for item in body["items"]:
        assert 0 <= item["confidence"] <= 1
        assert all(value != "" for value in item["data"].values())


def test_extract_unknown_doc_type_is_classified_first():
    body = client.post("/extract", json={"text": LAB_REPORT, "doc_type": "unknown"}).json()
    assert body["doc_type"] == "lab_report"


def test_extract_rejects_invalid_doc_type():
    assert client.post("/extract", json={"text": "x", "doc_type": "xray"}).status_code == 422


def test_handwritten_prescription_keeps_literal_strengths_and_separate_rows(monkeypatch):
    monkeypatch.setenv("LLM_PROVIDER", "ollama")
    text = (
        "Rx\n1 Tab Paracetamol 500mg\n1 tablet every 8 hours\n"
        "② Oral nifedipine .3 mg / kg / day in divided doses\n"
        "3 IM Diclofenac 75mg\n4 Tab Metformin 500mg\nVitamin C 1000mg (Calgorit)\n"
        "4 tabs stat, 4 tabs after 8 hours\n"
        "Furosemide 2mg 1kg | dose IV\nSyp. Amoxicillin 250mg/5ml\n"
        "Tab Amlodipine 5 OD\nAllergy to amlodipine 5mg"
    )
    response = client.post("/extract", json={"text": text, "doc_type": "prescription", "ocr_mode": "handwriting"})
    assert response.status_code == 200
    result = response.json()
    assert result["provider"] == "rules"
    meds = {item["data"]["generic_name"]: item for item in result["items"] if item["kind"] == "medication"}
    assert {name: (item["data"]["dose_value"], item["data"]["dose_unit"]) for name, item in meds.items()} == {
        "Paracetamol": (500, "mg"), "Nifedipine": (0.3, "mg/kg/day"), "Diclofenac": (75, "mg"),
        "Vitamin C": (1000, "mg"), "Furosemide": (None, None),
        "Amoxicillin": (250, "mg/5ml"), "Amlodipine": (None, None), "Metformin": (500, "mg"),
    }
    assert meds["Paracetamol"]["data"]["instructions"] == "1 tablet every 8 hours"
    assert "1kg" in meds["Furosemide"]["data"]["instructions"]
    assert all(item["grounded"] and item["confidence"] < 0.85 for item in meds.values())


def test_handwritten_abbreviation_is_kept_for_review():
    response = client.post("/extract", json={"text": "② PCM 500mg", "doc_type": "prescription", "ocr_mode": "handwriting"})
    assert response.status_code == 200
    item, = response.json()["items"]
    assert item["source_text"] == "② PCM 500mg"
    assert item["data"]["name_original"] == "PCM"
    assert item["data"]["generic_name"] == "Paracetamol"
    assert item["data"]["brand_name"] is None
    assert item["data"]["dose_value"] == 500
    assert any("Confirm that 'PCM'" in issue for issue in item["issues"])


def test_handwriting_uses_vision_even_when_pdf_has_a_text_layer(monkeypatch):
    import base64

    monkeypatch.setenv("OCR_HANDWRITING_MODEL", "local-test-model")

    def pretend_ollama(request):
        body = json.loads(request.content)
        assert request.url.path == "/api/chat"
        assert body["model"] == "local-test-model"
        photo = Image.open(io.BytesIO(base64.b64decode(body["messages"][0]["images"][0])))
        assert photo.format == "JPEG"
        return httpx.Response(200, json={"message": {"content": "Rx\nBP 120/80"}})

    original_client = httpx.Client
    monkeypatch.setattr("app.ocr.httpx.Client", lambda **options: original_client(
        transport=httpx.MockTransport(pretend_ollama), **options
    ))
    pdf = _text_pdf(["A printed header with enough words to count as a PDF text layer"])
    response = client.post("/ocr", data={"mode": "handwriting"}, files={"file": ("r.pdf", pdf, "application/pdf")})
    assert response.status_code == 200
    assert response.json()["method"] == "handwriting"
    assert response.json()["text"] == "Rx\nBP 120/80"


def test_handwriting_unconfigured_returns_service_unavailable(monkeypatch):
    monkeypatch.delenv("OCR_HANDWRITING_MODEL", raising=False)
    response = client.post(
        "/ocr", data={"mode": "handwriting"},
        files={"file": ("r.png", _image_png(["Rx"]), "image/png")},
    )
    assert response.status_code == 503


@pytest.mark.parametrize("mode,limit", [("standard", 30), ("handwriting", 3)])
def test_pdf_reports_page_limit_before_processing(mode, limit, monkeypatch):
    monkeypatch.setenv("MAX_PDF_PAGES", "30")
    monkeypatch.setenv("OCR_HANDWRITING_MODEL", "local-test-model")
    with pymupdf.open() as doc:
        for _ in range(limit + 1):
            doc.new_page()
        pdf = doc.tobytes()
    response = client.post("/ocr", data={"mode": mode}, files={"file": ("r.pdf", pdf, "application/pdf")})
    assert response.status_code == 413
    assert response.json()["detail"] == {"code": "pdf_page_limit", "pages": limit + 1, "limit": limit, "mode": mode}


@pytest.mark.parametrize("text,reason,status", [
    ("Rx\nBP 120/80", "stop", 200),
    ("[illegible] …", "stop", 422),
    ("Rx\nBP 120/80", "length", 422),
])
def test_qwen_handwriting_requires_a_readable_complete_response(text, reason, status, monkeypatch):
    monkeypatch.setenv("OCR_HANDWRITING_MODEL", "qwen3-vl:2b")

    def pretend_ollama(request):
        body = json.loads(request.content)
        assert request.url.path == "/api/generate"
        assert body["raw"] and body["images"]
        assert "[img-0]" in body["prompt"] and body["prompt"].endswith("</think>\n\n")
        return httpx.Response(200, json={"response": text, "done_reason": reason})

    original_client = httpx.Client
    monkeypatch.setattr("app.ocr.httpx.Client", lambda **options: original_client(
        transport=httpx.MockTransport(pretend_ollama), **options
    ))
    response = client.post("/ocr", data={"mode": "handwriting"}, files={"file": ("r.png", _image_png(["Rx"]), "image/png")})
    assert response.status_code == status
    if status == 422:
        assert response.json()["detail"]["code"] == "unreadable_handwriting"
    else:
        assert response.json()["text"] == text


@pytest.mark.parametrize("text,medication", [
    ("छुट्टी का सारांश\nनिदान: दमा\nएलर्जी: पेनिसिलिन\nगोली एम्लोडिपिन ५ मिलीग्राम\nदोबारा जाँच: १२/०४/२०२६", "एम्लोडिपिन"),
    ("డిశ్చార్జ్ సారాంశం\nనిర్ధారణ: ఆస్తమా\nఅలెర్జీ: పెనిసిలిన్\nమాత్ర అమ్లోడిపిన్ ౫ మిల్లీగ్రాములు\nతదుపరి సందర్శన: ౧౨/౦౪/౨౦౨౬", "అమ్లోడిపిన్"),
])
def test_multilingual_discharge_items_are_grounded_and_require_review(text, medication):
    response = client.post("/extract", json={"text": text, "doc_type": "unknown"})
    assert response.status_code == 200
    result = response.json()
    assert result["doc_type"] == "discharge_summary"
    items = {item["kind"]: item for item in result["items"]}
    assert set(items) == {"allergy", "diagnosis", "encounter", "medication"}
    assert items["allergy"]["data"]["substance"] == "Penicillin"
    assert items["diagnosis"]["data"]["name"] == "Asthma"
    med = items["medication"]["data"]
    assert medication in med["name_original"]
    assert (med["generic_name"], med["dose_value"], med["dose_unit"]) == ("Amlodipine", 5, "mg")
    assert all(item["grounded"] and item["source_text"] in text for item in items.values())
    assert all(any("Confirm this clinical detail" in issue for issue in item["issues"]) for item in items.values())


def test_multilingual_vital_readings_keep_the_original_quotes():
    text = "रक्तचाप १२०/८०   नाड़ी ७२\nబరువు ౬౮ kg\nWeight: 150 lbs\nTarget weight: 75 kg"
    response = client.post("/extract", json={"text": text, "doc_type": "prescription"})
    assert response.status_code == 200
    readings = [item for item in response.json()["items"] if item["kind"] == "vital_sign"]
    assert [(r["data"]["code"], r["data"]["value"]) for r in readings] == [
        ("blood_pressure", 120), ("pulse", 72), ("weight", 68), ("weight", 68.039),
    ]
    assert readings[0]["data"]["diastolic"] == 80
    assert all(r["grounded"] and r["source_text"] in text for r in readings)
