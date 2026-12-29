# e-Prescription QR Handoff

Part of [Open MSME](https://sreenivas-sadhu-prabhakara.github.io/openmsme/): free, open-source tools for micro and small businesses in India and the Philippines.

## What it does

A doctor fills in a structured prescription, and the tool issues it as a **signed QR code** plus a printable page or A4 PDF for the patient to carry. The pharmacy scans the code with its own copy of the tool and sees the exact medicine, strength, dose and quantity, with the quantity written in words as well as figures. The tool checks the doctor's Ed25519 signature against a key the pharmacy registered, checks the validity date on the day of dispensing, and records what is dispensed in an append-only register.

Checks it makes before issuing:

- **Numbers.** A missing leading zero (`.5`) prints as `0.5` and a trailing zero (`5.0`) prints as `5`. A comma is accepted only as a well-formed thousands separator (`1,000` or `1,00,000`); `1,5`, `80,50` and `1,00,00` are refused with a message.
- **Quantity.** When the dose and the quantity are in the same unit, the quantity must equal dose × times a day × days, rounded up to a whole unit. A mismatch must be confirmed. When the units differ, the tool says the quantity was **not** checked.
- **Antimicrobials.** Every line must be marked antimicrobial or not, with no default. Antibiotics, anti-infectives and antivirals are split onto their own prescription with their own validity.
- **Controlled medicines.** Dangerous drugs, narcotics, psychotropics and Schedule X medicines are refused.
- **Duplicates.** The same medicine typed twice (`Amoxicillin`, ` amoxicillin `) is refused.
- **Blocking settings.** Issuing is blocked until the doctor's name and registration number are set and the validity figures are confirmed. Changing a validity figure clears the confirmation.

Checks it makes at the pharmacy:

- **Signature.** The code is verified only against keys the pharmacy registered. A key carried in the code itself is never trusted. Registering a key requires ticking that its fingerprint was compared with the doctor's own copy.
- **Scan results.** Each scan comes out as one of these, and none of the failures shows the medicines:
  - verified;
  - NOT VERIFIED (unknown key);
  - not accepted (retired key);
  - ALTERED OR DAMAGED;
  - COULD NOT READ.
- **Dates.** A prescription is refused after its last valid day, or when it is dated after today. "Today" is taken by the server at the moment of dispensing.
- **Quantity left.** The tool refuses to dispense more than is left at this pharmacy. What is left is replayed from the register, never stored.
- **Corrections.** A correction from the same doctor's key blocks the prescription it replaces.
- **Voids.** A wrong register entry is voided by a new entry with a reason. Nothing is edited or deleted.

## Who it's for

Single-doctor clinics and the neighbourhood pharmacies their patients use, in India and the Philippines. A clinic with its own dispensary can use both halves on one install.

## The rules it implements

| Rule | What the tool does with it | Source | Checked |
|---|---|---|---|
| DOH-DILG-PhilHealth Joint Administrative Order 2021-0001 (PH), written for telemedicine consultations | Antibiotics, anti-infectives and antivirals go on their own prescription, valid 1 week. Other medicines are valid 60 days. Prescriptions carry the doctor's name, licence number, signature and PTR number if applicable. The 7 and 60 days are preset but must be confirmed by the doctor. | https://law.upd.edu.ph/wp-content/uploads/2022/06/DOH-DILG-PHIC-Joint-Administrative-Order-No-2021-0001.pdf | Read 29 Dec 2026 in this copy's text layer: VII.B.8.d (a separate electronic prescription for all antibiotics, anti-infectives and anti-virals), 8.f (digital signature, name, licence number, PTR if applicable), 9.a (valid "within one (1) week after its issuance" and "within 60 days after its issuance"). Also the Open MSME law check of 22 Dec 2026. |
| FDA Circular 2020-037 (PH) | **Not cited.** Its own text limited it to 12 September 2021. | (law check, 22 Dec 2026) | 22 Dec 2026 |
| Telemedicine Practice Guidelines 2020 (IN), Board of Governors in supersession of the MCI, and the FAQ of April 2020 | Prescriptions carry the doctor's registration number and a signature. The patient may take the code to any pharmacy. Schedule X, narcotic and psychotropic medicines are refused (the guidelines' prohibited list). | https://aiims.edu/images/pdf/notice/FAQ_Telemedicine.pdf (FAQ Q7, Q12, Q17) | Read 29 Dec 2026. Whether the 2020 guidelines are still in force was **not confirmed**. |
| Validity of a prescription in India | **No figure found.** The tool starts at none, and the clinic types its own figures, labelled "unverified: check current rules". Issuing is blocked until they are confirmed. | none | 29 Dec 2026 |
| Blocking dangerous drugs / S-2 licence medicines (PH) and Schedule X (IN) | Refused in both countries as a safety choice of this tool. | not a cited rule | |
| Leading zero, no trailing zero, words beside figures | A medication-safety practice, not a statute in either country. | not a cited rule | |

Every validity figure lives in one file, `internal/rx/params.go`. Each prescription carries the figure and the short rule text it was issued under, inside the signed text, so a later settings change cannot make an old prescription read differently.

## Install and run

```sh
go build
./e-prescription-qr-handoff -addr 127.0.0.1:8080 -data ./e-prescription-qr-handoff-data.json
```

Open http://127.0.0.1:8080. It needs Go 1.25 or later, standard library only. Tests: `go test ./...`.

Two files are kept, both readable only by the account that runs the tool:

- **The data file**: the doctor's profile, every issued prescription, the pharmacy's registered keys, scanned prescriptions and the dispensing register.
- **`<data file>.signing-key`**: the doctor's private key, made on first use and never written into the data file.

**Who can read them:** anyone who can sign in to that computer account, plus anyone holding a backup copy. Back both files up. If the key is lost, a new one is made and every pharmacy must register the new key card.

The tool refuses to start on an empty or damaged data file or key file, instead of opening it as empty. Saves go through a temporary file and a rename.

## Scope and accuracy: what it does NOT do

- **No sync between pharmacies or devices.** There is no server. A pharmacy cannot learn that another pharmacy dispensed the same code. Mark the patient's printed copy, as with paper.
- **No cancellation notice.** A correction names the prescription it replaces. Only a pharmacy that has scanned the correction refuses the old one.
- **Not a certified digital signature.** The Ed25519 signature proves the key holder and the integrity of the text. It is not a certifying-authority signature of the kind India's IT Act 2000 or the Philippines' RA 8792 may require. The printed page has a line for a handwritten signature.
- **Not private.** The QR is signed, not encrypted: anyone who scans it reads the patient's name and medicines.
- **No drug data.** No interactions, dose ranges or drug classes. The doctor classifies every line, and the pharmacist is shown that classification.
- **The PDF prints Latin letters only (including ñ, é).** A name in Devanagari or another script is refused for the PDF with a message, and the browser Print page is used instead. The tool never prints a `?` in place of a letter.
- **The camera and photo scan** need a browser with a built-in QR reader (`BarcodeDetector`, for example Chrome). Elsewhere, use a handheld scanner set to the US keyboard layout, or paste the text from a phone's scanner.
- **No outbound network calls of any kind.**
- It does not make a prescription lawful or a clinic or pharmacy compliant.

## Licence

MIT. See [LICENSE](LICENSE).
