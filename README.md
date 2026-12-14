# MedVault — AI-Assisted Personal Health Record

> Upload the prescriptions, lab reports and discharge summaries you already have, as PDFs
> or phone photos. MedVault reads them, organizes them into a **structured timeline**, tracks
> your **lab values across different labs and units**, and keeps an up-to-date
> **medication list**. Every fact links back to the document it came from.

*College minor project, Semester 7. MedVault stores and processes records, extracts structured
facts, and helps users compare and share their records.*

⚠️ MedVault organizes records. It does not diagnose, and it is not medical advice.

---

## What it does

| | Feature |
|---|---|
| 🔐 | Accounts, plus **family profiles** (Me / Dad / Mom…), each with its own records |
| 📤 | Drag-and-drop upload (PDF/PNG/JPEG/WEBP, ≤ 20 MB) with progress bars, duplicate detection, search and filters |
| ⚙️ | **Background processing pipeline** with a live progress display (OCR → classify → extract → validate) and automatic retries |
| 🔎 | **OCR**: reads embedded PDF text and printed English, Hindi, and Telugu in the Docker setup. A local vision model can transcribe handwritten prescriptions. |
| 🏷️ | **Classification** into prescription, lab report, discharge summary or other |
| 🧠 | **AI extraction** of lab results, medicines, diagnoses, allergies and visits/follow-ups (local LLM via Ollama, Anthropic, or an offline rules engine) |
| 📏 | **Normalization**: `Hb`/`HGB`/`Haemoglobin` → Hemoglobin; `136 g/L` → `13.6 g/dL`; `Pan 40` → Pantoprazole 40 mg; `1-0-1` → twice daily |
| ✅ | **Human-in-the-loop review**: anything uncertain waits for you to confirm or correct it before it enters your record |
| 🗓️ | **Timeline** of visits, tests and prescriptions, with upcoming follow-ups |
| 📈 | **Lab trends**: a chart for each test with its reference range shaded, plus "as printed on the report" values |
| 🫀 | **Vitals**: blood pressure, pulse, and weight, with reading history and links to the source documents |
| 💊 | **Medications**: current vs past, dose history, morning/afternoon/night schedule, "not in your latest prescription — confirm" |
| 🔔 | **Record changes**: prescription changes, lab movements, new diagnoses and conflicting allergy declarations |
| 💬 | **Record copilot**: local Ollama chat with follow-up questions and links to the source documents |
| 🩺 | **Doctor summary**: print a compact record or create a revocable link that expires automatically |

## How the AI is kept reliable

The LLM is treated as an **untrusted component**:

1. **The LLM only copies text; code interprets it.** The model copies fields exactly as written
   (`"1-0-1"`, `"HGB 136 g/L"`). Tested, deterministic code converts units, maps brands to
   generics and expands dosing shorthand. In our benchmark a 9B model misread `1-0-1` as
   three times a day, which is why the work is split this way.
2. **Grounding check.** Every value must come with the exact quote it was taken from. If that
   quote isn't actually in the document, the value is flagged as a possible hallucination.
3. **Confidence score.** It combines how sure the model was, the grounding check, whether the
   value could be normalized, and the OCR quality. Only values that are ≥ 0.85 confident,
   grounded and have no issues are accepted automatically.
4. **Second validation in Go.** The backend checks every value again (types, allowed values,
   ranges, dates) before anything is saved, including the corrections users make.
5. **Staging before the record.** Extracted values sit in a separate staging table. Only
   accepted ones reach your record, and rejecting one later removes it again.

See **[docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)** for diagrams, the data model and the
security design, and **[docs/CONTRACTS.md](docs/CONTRACTS.md)** for the API specification.

## Architecture

```
Browser ─► Next.js (TypeScript, Tailwind, shadcn/ui) ─► Go REST API ─► PostgreSQL
                                                          │   └──────► S3 storage (SeaweedFS)
                                                          └─► Redis queue ─► Go worker ─► Python AI service
                                                                                         (FastAPI · Tesseract ·
                                                                                          Ollama/Anthropic/rules)
```

| Folder | What | Stack |
|---|---|---|
| `backend/` | REST API + background worker | Go 1.26, chi, pgx, Asynq, minio-go |
| `ai-service/` | OCR, classification, extraction, normalization, evaluation | Python 3.12, FastAPI, PyMuPDF, Tesseract |
| `frontend/` | Web app | Next.js 16, TypeScript, Tailwind v4, shadcn/ui, TanStack Query, Recharts |
| `docs/` | Architecture and API contracts | Markdown, Mermaid |

## Quick start (local development)

**Prerequisites:** Docker, Go ≥ 1.26, Python ≥ 3.12, Node ≥ 22, `tesseract` (with English
data). Optional: [Ollama](https://ollama.com) with `ollama pull llama3.1:8b`.

```bash
make infra        # Postgres, Redis, S3 storage in Docker
make setup        # Go modules, Python venv, npm install

# then, each in its own terminal:
make ai           # AI service      → http://localhost:8000
make api          # Go API          → http://localhost:8080
make worker       # Go worker
make web          # Frontend        → http://localhost:3000
```

Open http://localhost:3000, create an account, and upload documents.

### Or run everything in Docker

```bash
make up           # builds and starts all services → http://localhost:3000
make down
```

Inside Docker, the AI service uses `http://host.docker.internal:11434` by default. On Linux,
if Ollama listens only on `127.0.0.1`, bind a local forwarder on the Docker gateway and restrict
it to the MedVault network. With `socat` installed, run the following after `make up` and keep
it running while using Ollama from MedVault.

```bash
gateway=$(docker compose exec -T ai-service getent hosts host.docker.internal | awk 'NR == 1 {print $1}')
subnet=$(docker network inspect medvault_default --format '{{(index .IPAM.Config 0).Subnet}}')
socat "TCP4-LISTEN:11434,bind=$gateway,reuseaddr,fork,range=$subnet" TCP4:127.0.0.1:11434
```

Set `OLLAMA_URL` if the AI service uses a different endpoint. SeaweedFS uses 64 MiB volumes
with up to 16 volumes by default. Adjust `SEAWEED_VOLUME_SIZE_MB` and `SEAWEED_MAX_VOLUMES`
to fit the host's available storage.

### Local Record Copilot chat

With Ollama running and reachable from Docker, install the default chat model and start MedVault.

```bash
ollama pull qwen2.5:1.5b && make up
```

Open **Record copilot** for a profile and ask about its records. Try “What was my latest
hemoglobin?” followed by “What was the reading before that?” The conversation stays in the current
page. Open **Sources** under an answer to see the evidence cards and original documents.
When a question is unclear or has no matching evidence, the chat can ask for more detail.
Ask “Which facilities issued my prescriptions?” to see the facility names recorded on prescriptions.
Earlier readings, dated trends, and allergy conflicts use values and dates directly from the record.

Use `COPILOT_MODEL` to select a different installed local chat model. `OLLAMA_URL` selects the
Ollama endpoint the AI service can reach. Copilot uses this model independently of
`LLM_PROVIDER`, which configures document extraction. If the model is unavailable or cannot
produce an answer with valid source references, the page shows the record search results.

### Choosing the extraction engine

| `LLM_PROVIDER` | Behaviour |
|---|---|
| `auto` (default) | Anthropic if `ANTHROPIC_API_KEY` is set, otherwise Ollama if it's running, otherwise rules |
| `ollama` | Local model (`OLLAMA_MODEL`, default `llama3.1:8b`) combined with the rules engine; ~40 s/document on a laptop GPU |
| `anthropic` | Claude via API (`ANTHROPIC_MODEL`), combined with the rules engine |
| `rules` | Fully offline and deterministic, ~0.3 s/document. Best for demos without a GPU |

### OCR languages and handwriting

Docker includes English, Hindi, and Telugu Tesseract language packs. For native development,
install the desired packs and set `TESSERACT_LANGUAGES=eng+hin+tel` before running `make ai`.
List installed packs with `tesseract --list-langs`. For a document set mostly in one language,
put that language first, for example `tel+eng`.
Supported Hindi and Telugu clinical labels cover selected medications, diagnoses, allergies,
and follow-up dates. Extracted clinical details in these scripts retain the original text for review.

For handwritten prescriptions, pull an Ollama vision model and set `OCR_HANDWRITING_MODEL`
when starting the AI service. For Docker, pass the same variable to `make up` and use the host
Ollama setup above.

```bash
ollama pull qwen3-vl:2b
OCR_HANDWRITING_MODEL=qwen3-vl:2b make ai
```

The handwriting verification also used `qwen3.5:9b`. If it is installed locally, set
`OCR_HANDWRITING_MODEL=qwen3.5:9b` to use it for transcription.

Select **Use handwriting OCR** when uploading, or enable it in an existing document’s details,
save, and select **Reprocess**. Standard OCR accepts PDFs up to 30 pages by default (`MAX_PDF_PAGES`).
Handwriting OCR accepts images and PDFs up to three pages. Split larger PDFs before uploading.
When handwriting OCR returns an unreadable or incomplete result, the document shows a processing
error and the original stays available.
Check the extracted readings and medicines against the original in **Review** before accepting
them. The vision model receives page images through the configured Ollama endpoint.
MedVault parses handwriting transcripts with the rules engine. It keeps each medicine tied to its
original OCR excerpt and preserves compound units such as `mg/kg/day`. A strength with an unclear
unit stays blank for review.

## Demo

`ai-service/eval/demo/` contains 9 documents for a fictional patient covering Jan–Sep 2026:
two different labs (one reports hemoglobin in g/L and glucose in mmol/L), three
prescriptions, a discharge summary with a penicillin allergy, a phone photo of a CBC report,
and a pharmacy bill. Upload them in the order listed in
[its README](ai-service/eval/demo/README.md) to see:

- HbA1c rising 5.8 → 6.2 → 6.5 %, and hemoglobin falling 14.2 → 12.4 g/dL, with results from
  both labs merged into one trend
- Amlodipine dose history 5 → 10 mg; Atorvastatin flagged *"not in your latest prescription"*
  after the switch to Rosuvastatin
- An OCR misread on the phone photo (`10³/µL` read as `1043/pL`) sent to **Review** rather than
  silently saved
- A follow-up on 15 Nov 2026 pinned at the top of the timeline

## Testing

```bash
make test           # everything
make test-backend   # Go: unit + integration tests against real Postgres (needs `make infra`)
make test-ai        # Python: 177 tests
make test-web       # Frontend: typecheck, lint, 70 Vitest tests
make eval           # extraction accuracy on the labelled dataset
```

The Go integration tests run the real router, database and pipeline with a scripted fake AI
service. They cover auth, isolation between users (one user can't reach another's records),
upload validation, the review workflow, reprocessing and deletion. CI runs all three suites
(`.github/workflows/ci.yml`).

## Evaluation

The dataset is 40 labelled synthetic Indian-style documents (`ai-service/eval/dataset/`):
20 text PDFs, 8 scanned PDFs, 8 phone photos and 4 screenshots.

| Engine | Docs | Type accuracy | Lab F1 | Medication F1 | Auto-accept precision | Time/doc |
|---|---:|---:|---:|---:|---:|---:|
| Rules (offline) | 40 | 1.00 | 0.976 | 0.986 | 0.996 | 0.3 s |
| Ollama llama3.1:8b + rules | 6* | 1.00 | 1.000 | 0.875 | 1.000 | 38 s |

\* a type-balanced subset, because the local model is slow. *Auto-accept precision* is the
share of automatically accepted values that are correct. It is the number that matters for
safety, because everything else goes through human review.

**Read these numbers with care.** The documents are synthetic and cleaner than real scans,
and the same team wrote both the generator and the rules engine. Expect lower accuracy on
real-world documents, and use the review screen.

## Project structure

```
backend/
  cmd/api, cmd/worker        entry points
  internal/api               HTTP handlers, auth & rate-limit middleware, integration tests
  internal/pipeline          OCR → classify → extract → validate job
  internal/extraction        validation of all AI output and user corrections
  internal/store             PostgreSQL access (ownership enforced in SQL)
  internal/db/migrations     schema
ai-service/
  app/ocr.py, classify.py    OCR and document classification
  app/extract/               LLM providers, rules extractor, ensemble pipeline
  app/normalize/             lab, medicine, dosing, date normalizers + grounding
  app/data/                  lab test and medicine dictionaries
  eval/                      dataset generator, demo set, evaluation harness, results
frontend/src/
  app/                       routes (login, profiles, /p/[profileId]/…)
  components/                UI by feature area
  lib/                       typed API client, contract types, helpers
docs/                        ARCHITECTURE.md, CONTRACTS.md
```

## Record tools

- **Record changes** reflects processed uploads and review decisions automatically. It compares
  comparable lab values and accepted prescription facts, surfaces explicit stop instructions,
  and flags medicines omitted from a later list for confirmation. Lab movements use a 10%
  comparison threshold or a change in the recorded reference-range flag.
- **Allergy conflicts** link an accepted allergy and a conflicting declaration from another
  document. MedVault keeps both sources available for review.
- **Record copilot** uses accepted record facts or relevant OCR excerpts as evidence for its
  local chat answers. The Docker database enables pgvector to rank excerpts using offline
  word features. Plain PostgreSQL uses full-text ranking.
- **Doctor summary** includes allergies, conflicts, diagnoses, medicines, recent labs and
  upcoming follow-ups. Share links open the latest compact summary for 1 hour, 24 hours or
  7 days. The owner can revoke a link from the summary page.

Lab ranges come from the report or your corrections. A flag can come from a printed flag or a
printed range. If both are absent, the result stays unflagged. The upgrade archives older
automatic interpretations whose provenance was never stored. Existing measured values and
user-reviewed interpretations remain available. Reprocessing an original can restore its
printed ranges and flags.

## Known limitations

- Handwriting accuracy varies with legibility and the local vision model. Some handwritten
  prescriptions may need manual interpretation.
- Multilingual OCR transcribes the original script. Structured extraction depends on the
  labels and format in each document. Vitals currently cover blood pressure, pulse, and weight.
