"""Normalize supported Hindi and Telugu clinical labels for the rules engine."""

import re
import unicodedata

REGIONAL_SCRIPT = re.compile(r"[\u0900-\u097f\u0c00-\u0c7f]")
_DIGITS = str.maketrans("०१२३४५६७८९౦౧౨౩౪౫౬౭౮౯", "01234567890123456789")
_INVISIBLE = str.maketrans("", "", "\u200c\u200d")

_HEADINGS = {
    "अस्पताल से छुट्टी का सारांश": "Discharge summary",
    "छुट्टी का सारांश": "Discharge summary",
    "डिस्चार्ज सारांश": "Discharge summary",
    "డిశ్చార్జ్ సారాంశం": "Discharge summary",
    "ఆసుపత్రి డిశ్చార్జ్ సారాంశం": "Discharge summary",
    "छुट्टी की तारीख": "Date of discharge",
    "डिस्चार्ज की तारीख": "Date of discharge",
    "డిశ్చార్జ్ తేదీ": "Date of discharge",
    "भर्ती की तारीख": "Date of admission",
    "చేరిన తేదీ": "Date of admission",
    "निदान": "Diagnosis",
    "अंतिम निदान": "Final diagnosis",
    "రోగ నిర్ధారణ": "Diagnosis",
    "నిర్ధారణ": "Diagnosis",
    "एलर्जी": "Allergies",
    "दवा से एलर्जी": "Drug allergies",
    "ఎలర్జీ": "Allergies",
    "అలెర్జీ": "Allergies",
    "మందుల అలెర్జీలు": "Drug allergies",
    "दोबारा जाँच": "Follow-up",
    "दोबारा जांच": "Follow-up",
    "अनुवर्ती जाँच": "Follow-up",
    "फॉलो-अप": "Follow-up",
    "తదుపరి సందర్శన": "Follow-up",
    "తదుపరి పరీక్ష": "Follow-up",
    "फॉलो अप": "Follow-up",
    "पर्चा": "Prescription",
    "प्रिस्क्रिप्शन": "Prescription",
    "ప్రిస్క్రిప్షన్": "Prescription",
}

_FINDINGS = {
    "दमा": "Asthma", "अस्थमा": "Asthma", "ఆస్తమా": "Asthma", "ఉబ్బసం": "Asthma",
    "पेनिसिलिन": "Penicillin", "పెనిసిలిన్": "Penicillin",
    "कोई ज्ञात एलर्जी नहीं": "No known allergies", "एलर्जी नहीं": "No known allergies",
    "తెలిసిన అలెర్జీలు లేవు": "No known allergies", "అలెర్జీలు లేవు": "No known allergies",
}

_MEDICATIONS = {
    "एम्लोडिपिन": "Amlodipine", "एम्लोडिपीन": "Amlodipine",
    "अम्लोडिपिन": "Amlodipine", "अम्लोडिपीन": "Amlodipine",
    "అమ్లోడిపిన్": "Amlodipine", "ఆమ్లోడిపిన్": "Amlodipine",
    "पैरासिटामोल": "Paracetamol", "पेरासिटामोल": "Paracetamol", "పారాసెటమాల్": "Paracetamol",
    "मेटफॉर्मिन": "Metformin", "मेटफार्मिन": "Metformin", "మెట్ఫార్మిన్": "Metformin",
    "गोली": "Tab.", "टैबलेट": "Tab.", "మాత్ర": "Tab.",
    "मिलीग्राम": "mg", "మిల్లీగ్రాములు": "mg", "మిల్లీగ్రాము": "mg",
    "माइक्रोग्राम": "mcg", "మైక్రోగ్రాములు": "mcg",
    "मिलीलीटर": "ml", "మిల్లీలీటర్లు": "ml",
    "दिन": "days", "రోజులు": "days", "రోజు": "day",
    "सप्ताह": "weeks", "వారాలు": "weeks",
}


def _tokens(aliases: dict[str, str]) -> re.Pattern[str]:
    words = "|".join(re.escape(word) for word in sorted(aliases, key=len, reverse=True))
    return re.compile(rf"(?<![\w\u0900-\u097f\u0c00-\u0c7f])(?:{words})(?![\w\u0900-\u097f\u0c00-\u0c7f])")


_FINDING_TOKENS = _tokens(_FINDINGS)
_MEDICATION_TOKENS = _tokens(_MEDICATIONS)
_SECTION = re.compile(
    r"^(?P<label>" + "|".join(re.escape(word) for word in sorted(_HEADINGS, key=len, reverse=True))
    + r")(?=\s|[:：\-–]|$)\s*[:：\-–]?\s*(?P<value>.*)$"
)


def regional_digits(text: str) -> str:
    return text.translate(_DIGITS)


def _clean_script(text: str) -> str:
    return unicodedata.normalize("NFC", regional_digits(text).translate(_INVISIBLE))


def clinical_line(line: str) -> str:
    """Create a rules-only view while retaining the original OCR for citations."""
    if not REGIONAL_SCRIPT.search(line):
        return line
    cleaned = _clean_script(line).strip()
    match = _SECTION.match(cleaned)
    if not match:
        return _FINDING_TOKENS.sub(lambda m: _FINDINGS[m[0]], cleaned)
    heading = _HEADINGS[match["label"]]
    value = _FINDING_TOKENS.sub(lambda m: _FINDINGS[m[0]], match["value"])
    return heading if heading in {"Discharge summary", "Prescription"} else f"{heading}: {value}"


def medication_line(line: str) -> str:
    if not REGIONAL_SCRIPT.search(line):
        return line
    return _MEDICATION_TOKENS.sub(lambda m: _MEDICATIONS[m[0]], _clean_script(line))


def has_regional_discharge_summary(text: str, rules_text: str) -> bool:
    # OCR can lose part of the heading. Require the summary marker and both clinical
    # labels before treating a partially read heading as a discharge summary.
    return (any(marker in text for marker in ("సారాంశం", "सारांश"))
            and "Diagnosis:" in rules_text and "Follow-up:" in rules_text)
