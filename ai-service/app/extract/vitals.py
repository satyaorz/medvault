"""Recognize labelled vital readings in the original OCR text."""

from __future__ import annotations

import re
from collections.abc import Iterator

_SEP = r"\s*(?:[:=–-]\s*)?"
_END = r"(?![\d./])"
_BP = re.compile(
    r"(?<!\w)(?:blood\s+pressure|b\.?\s*p\.?|रक्त\s*चाप|రక్త\s*పోటు)"
    + _SEP + r"(?P<value>\d{2,3})\s*[/⁄]\s*(?P<diastolic>\d{2,3})"
    + _END + r"(?!\s*kpa)(?:\s*mm\s*hg)?",
    re.I,
)
_PULSE = re.compile(
    r"(?<!\w)(?:pulse(?:\s+rate)?|heart\s+rate|hr(?=\s*[:=])|हृदय\s*गति|नाड़ी|నాడి|హృదయ\s*స్పందన)"
    + _SEP + r"(?P<value>\d{1,3})"
    + r"(?![\d.]|/(?!\s*min\b))(?:\s*(?:bpm|beats/min|/\s*min|प्रति मिनट|నిమిషానికి))?",
    re.I,
)
_WEIGHT = re.compile(
    r"(?<!\w)(?:weight|wt\.?|वजन|वज़न|బరువు)"
    + _SEP + r"(?P<value>\d{1,3}(?:\.\d{1,3}|,\d{1,2})?)\s*"
    + r"(?P<unit>kilograms?|kgs?|pounds?|lbs?|किलो(?:ग्राम)?|కిలో(?:గ్రాములు|లు)?)(?!\w)",
    re.I,
)
_CALCULATED_WEIGHT = re.compile(r"\b(?:ideal|estimated|target|adjusted|predicted)\s+(?:body\s+)?$", re.I)


def extract_vitals(text: str) -> Iterator[tuple[dict, str]]:
    for line in text.splitlines():
        for code, pattern in (("blood_pressure", _BP), ("pulse", _PULSE), ("weight", _WEIGHT)):
            for match in pattern.finditer(line):
                value = float(match["value"].replace(",", "."))
                diastolic = None
                if code == "blood_pressure":
                    diastolic = float(match["diastolic"])
                elif code == "weight":
                    if _CALCULATED_WEIGHT.search(line[:match.start()]):
                        continue
                    if match["unit"].lower().startswith(("lb", "pound")):
                        value = round(value * 0.45359237, 3)
                yield {
                    "code": code,
                    "value": value,
                    "diastolic": diastolic,
                    "measured_at": None,
                }, match[0].strip()
