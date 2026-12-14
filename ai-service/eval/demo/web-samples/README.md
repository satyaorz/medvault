# Public document samples

These samples exercise MedVault with layouts from outside the project. The English CBC is a fictional sample report. The Hindi and Telugu pages are educational handouts. Their text and example values appear under **OCR text**.

| Local sample filename | What happened | Source |
|---|---|---|
| `english-cbc.pdf` | The PDF text layer yielded 15 of the 20 printed lab rows. MedVault accepted 12 and sent 3 to Review. The five absolute differential counts were omitted. | [Complete Blood Count Sample Report](https://labtests.ir/labfa/sites/aacc-dlab/files/inline-files/CBC%20sample%20report%20with%20notes.pdf) |
| `english-cbc-scanned.png` | The scan yielded 10 candidates. MedVault accepted 4 and sent 6 to Review, including a WBC value that OCR read as 69 instead of 6.9. | [Same CBC report, page 1](https://labtests.ir/labfa/sites/aacc-dlab/files/inline-files/CBC%20sample%20report%20with%20notes.pdf#page=1) |
| `hindi-asha-page-35.png` | OCR recognized Hindi text with some transcription errors. MedVault classified the page as Other and created zero record items. | [NHSRC ASHA module, page 35](https://qps.nhsrcindia.org/sites/default/files/2021-05/Module%20For%20ASHA%20On%20NCDs-Hindi%20%282%29.pdf#page=35) |
| `hindi-bilingual-page-1.png` | OCR recognized both scripts, with some errors in the two-column reading order. MedVault classified the page as Other and created zero record items. | [Health Information Translations, page 1](https://storage.googleapis.com/healthinfotranslations-pdfdocs/HighBP_Hindi.pdf#page=1) |
| `telugu-wa-page-4.png` | OCR recognized Telugu text with some repeated words. MedVault classified the page as Other and created zero record items. | [Washington State Department of Health, page 4](https://waportal.org/sites/default/files/2024-01/Great-8-Advice-Sheets_All-Categories_TE_interactive.pdf#page=4) |
| `telugu-ap-page-43.png` | OCR recognized Telugu text with some transcription errors. MedVault classified the page as Other and created zero record items. | [Andhra Pradesh Commissionerate of Health and Family Welfare, page 43](https://cfw.ap.nic.in/pdf/COMMUNITY%20HEALTH%20PROBLEMS_BOOKS.pdf#page=43) |

The source links point to the original PDFs. The local PNGs were rendered from the indicated pages at 210 DPI with `pdftoppm`. These results used the Docker AI service with `TESSERACT_LANGUAGES=eng+hin+tel` and `LLM_PROVIDER=rules`. Upload in standard mode. For a multilingual demo that populates **Vitals**, use the [fictional vitals sheets](../multilingual/).
