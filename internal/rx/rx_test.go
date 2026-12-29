package rx

import (
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
	"time"
)

var manila = time.FixedZone("PHT", 8*3600)

func amox() LineInput {
	return LineInput{Generic: "Amoxicillin", Class: "antimicrobial", Strength: "500", StrengthUnit: "mg", Form: "capsule",
		Route: "oral", Dose: "1", DoseUnit: "capsule", PerDay: "3", Days: "7", Qty: "21", QtyUnit: "capsules"}
}

func paracetamol() LineInput {
	return LineInput{Generic: "Paracetamol", Class: "other", Strength: "500", StrengthUnit: "mg", Form: "tablet",
		Dose: "1", DoseUnit: "tablet", PerDay: "3", Days: "5", Qty: "15", QtyUnit: "tablets"}
}

func confirmedPH() Validity {
	v := DefaultValidity(Philippines)
	v.ConfirmedAt = "2026-12-01T09:00:00+08:00"
	return v
}

func doctor() Doctor { return Doctor{Name: "Dr Test Example", RegNo: "0000000", PTR: "PTR-1"} }

func counter() func() string {
	n := 0
	return func() string { n++; return fmt.Sprintf("RX-%d", n) }
}

func TestParseOrderRequiresEveryField(t *testing.T) {
	_, _, problems := ParseOrder(Order{Lines: []LineInput{{}}})
	fields := map[string]bool{}
	for _, p := range problems {
		fields[p.Field] = true
	}
	for _, f := range []string{"patientName", "generic", "class", "strength", "strengthUnit", "form", "dose", "doseUnit", "perDay", "days", "qty", "qtyUnit"} {
		if !fields[f] {
			t.Errorf("an empty %s was not reported", f)
		}
	}
	if _, _, p := ParseOrder(Order{Patient: Patient{Name: "A"}}); len(p) == 0 {
		t.Fatal("an order with no medicine was accepted")
	}
}

// Hazard: the tool issuing what it must not carry. The class has no default,
// and a controlled medicine is refused outright.
func TestControlledMedicinesAreRefusedAndClassHasNoDefault(t *testing.T) {
	l := paracetamol()
	l.Class = "controlled"
	_, _, problems := ParseOrder(Order{Patient: Patient{Name: "A"}, Lines: []LineInput{l}})
	if len(problems) != 1 || problems[0].Field != "class" || !strings.Contains(problems[0].Message, "does not issue") {
		t.Fatalf("controlled: %+v", problems)
	}
	l.Class = ""
	_, _, problems = ParseOrder(Order{Patient: Patient{Name: "A"}, Lines: []LineInput{l}})
	if len(problems) != 1 || problems[0].Field != "class" {
		t.Fatalf("empty class: %+v", problems)
	}
	l.Class = "— choose —" // the label of a placeholder option, submitted as a value
	if _, _, problems = ParseOrder(Order{Patient: Patient{Name: "A"}, Lines: []LineInput{l}}); len(problems) != 1 {
		t.Fatalf("unknown class accepted: %+v", problems)
	}
}

func TestStrengthUnitIsAClosedList(t *testing.T) {
	l := paracetamol()
	l.StrengthUnit = "U"
	if _, _, p := ParseOrder(Order{Patient: Patient{Name: "A"}, Lines: []LineInput{l}}); len(p) != 1 || p[0].Field != "strengthUnit" {
		t.Fatalf("U accepted as a unit: %+v", p)
	}
}

// Trap 20: one medicine typed two ways is caught.
func TestTheSameMedicineTypedTwiceIsRefused(t *testing.T) {
	a, b := paracetamol(), paracetamol()
	b.Generic = " paracetamol "
	_, _, p := ParseOrder(Order{Patient: Patient{Name: "A"}, Lines: []LineInput{a, b}})
	if len(p) != 1 || p[0].Line != 1 || !strings.Contains(p[0].Message, "line 1") {
		t.Fatalf("duplicate not caught: %+v", p)
	}
}

// Hazard: an extra zero on the quantity.
func TestQuantityIsCheckedAgainstDoseTimesFrequencyTimesDays(t *testing.T) {
	_, lines, _ := ParseOrder(Order{Patient: Patient{Name: "A"}, Lines: []LineInput{amox()}})
	if w := Warnings(lines); len(w) != 0 {
		t.Fatalf("21 = 1 x 3 x 7 but warned: %+v", w)
	}
	bad := amox()
	bad.Qty = "210"
	_, lines, _ = ParseOrder(Order{Patient: Patient{Name: "A"}, Lines: []LineInput{bad}})
	w := Warnings(lines)
	if len(w) != 1 || !strings.Contains(w[0].Message, "= 21") {
		t.Fatalf("210 against 21 not warned: %+v", w)
	}
	half := paracetamol()
	half.Dose, half.PerDay, half.Days, half.Qty = "0.5", "2", "5", "5" // half a tablet twice a day for 5 days = 5
	_, lines, _ = ParseOrder(Order{Patient: Patient{Name: "A"}, Lines: []LineInput{half}})
	if w := Warnings(lines); len(w) != 0 {
		t.Fatalf("0.5 x 2 x 5 = 5 but warned: %+v", w)
	}
	odd := paracetamol()
	odd.Dose, odd.PerDay, odd.Days, odd.Qty = "0.5", "3", "5", "8" // 7.5 rounds up to 8 whole tablets
	_, lines, _ = ParseOrder(Order{Patient: Patient{Name: "A"}, Lines: []LineInput{odd}})
	if w := Warnings(lines); len(w) != 0 {
		t.Fatalf("7.5 should round up to 8: %+v", w)
	}
	syrup := paracetamol()
	syrup.Form, syrup.Dose, syrup.DoseUnit, syrup.Qty, syrup.QtyUnit = "syrup", "5", "mL", "1", "bottle"
	_, lines, _ = ParseOrder(Order{Patient: Patient{Name: "A"}, Lines: []LineInput{syrup}})
	if w := Warnings(lines); len(w) != 1 || !strings.Contains(w[0].Message, "cannot be checked") {
		t.Fatalf("a quantity in another unit must say it was not checked, not pass silently: %+v", w)
	}
}

// Hazard: an antibiotic riding on a 60-day prescription.
func TestAntimicrobialsAreSplitOntoTheirOwnShortPrescription(t *testing.T) {
	p, lines, problems := ParseOrder(Order{Patient: Patient{Name: "A"}, Lines: []LineInput{paracetamol(), amox()}})
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, manila)
	out := Build(Philippines, confirmedPH(), doctor(), p, lines, "", "ORD-1", "KID", now, counter())
	if len(out) != 2 {
		t.Fatalf("got %d prescriptions", len(out))
	}
	anti, gen := out[0], out[1]
	if anti.Kind != KindAntimicrobial || len(anti.Lines) != 1 || anti.Lines[0].Generic != "Amoxicillin" {
		t.Fatalf("antimicrobial part: %+v", anti)
	}
	if anti.ValidDays != 7 || anti.LastValidDay != "2026-12-07" {
		t.Fatalf("antimicrobial validity %d through %s", anti.ValidDays, anti.LastValidDay)
	}
	if gen.Kind != KindGeneral || gen.ValidDays != 60 || gen.LastValidDay != "2027-01-29" {
		t.Fatalf("general validity %d through %s", gen.ValidDays, gen.LastValidDay)
	}
	if anti.Part != 1 || gen.Part != 2 || anti.Parts != 2 || anti.Order != gen.Order {
		t.Fatal("the two parts are not linked")
	}
	if !strings.Contains(anti.ValidBasis, "2021-0001") {
		t.Fatal("the rule is not stamped into the prescription")
	}
}

// The day of issue is day one: issued late on the 1st, a 7-day prescription
// still ends on the 7th, in the doctor's own time zone.
func TestLastValidDayCountsTheIssueDay(t *testing.T) {
	late := time.Date(2026, 12, 1, 23, 59, 0, 0, manila)
	if got := LastValidDay(late, 7); got != "2026-12-07" {
		t.Fatalf("got %s", got)
	}
	if got := LastValidDay(late, 1); got != "2026-12-01" {
		t.Fatalf("1 day: got %s", got)
	}
	if got := LastValidDay(time.Date(2028, 2, 25, 9, 0, 0, 0, manila), 7); got != "2028-03-02" {
		t.Fatalf("leap year: got %s", got)
	}
}

// Trap 3: an unsourced figure blocks issuing until the clinic sets and
// confirms it; a sourced one still needs confirming.
func TestValidityMustBeSetAndConfirmed(t *testing.T) {
	in := DefaultValidity(India)
	if in.Sourced || in.Ready() == nil || in.AntimicrobialDays != 0 {
		t.Fatalf("India must start blank and blocking: %+v", in)
	}
	in.AntimicrobialDays, in.OtherDays = 7, 30
	if in.Ready() == nil {
		t.Fatal("unconfirmed figures accepted")
	}
	in.ConfirmedAt = "now"
	if in.Ready() != nil {
		t.Fatal(in.Ready())
	}
	if DefaultValidity(Philippines).Ready() == nil {
		t.Fatal("unconfirmed Philippine figures accepted")
	}
}

// Trap 25 round trip: a prescription loaded back into the form for a
// corrected reissue parses to exactly the same lines.
func TestLineInputRoundTrips(t *testing.T) {
	big := paracetamol()
	big.Strength, big.StrengthUnit, big.Dose, big.DoseUnit, big.PerDay, big.Days, big.Qty, big.QtyUnit =
		"1,00,000", "units", "0.25", "vial", "1", "4", "1,000", "vial"
	p, lines, problems := ParseOrder(Order{Patient: Patient{Name: "A"}, Lines: []LineInput{amox(), big}})
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	var again []LineInput
	for _, l := range lines {
		again = append(again, l.Input())
	}
	_, back, problems := ParseOrder(Order{Patient: p, Lines: again})
	if len(problems) != 0 {
		t.Fatalf("the tool's own form values were refused: %+v", problems)
	}
	for i := range lines {
		if lines[i] != back[i] {
			t.Fatalf("line %d changed: %+v -> %+v", i, lines[i], back[i])
		}
	}
	if lines[1].StrengthText() != "100,000 units" {
		t.Fatalf("got %q", lines[1].StrengthText())
	}
}

func TestQtyTextSpellsTheNumberOut(t *testing.T) {
	l := Line{Qty: 21, QtyUnit: "capsules"}
	if got := l.QtyText(); got != "21 (twenty-one) capsules" {
		t.Fatalf("got %q", got)
	}
}

func TestDoctorNameAndRegistrationAreRequired(t *testing.T) {
	if len(DoctorProblems(Doctor{})) != 2 {
		t.Fatal("missing doctor details not reported")
	}
	if len(DoctorProblems(doctor())) != 0 {
		t.Fatal(DoctorProblems(doctor()))
	}
}

// ---------- signing and verifying ----------

func keys(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey, TrustedKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv, TrustedKey{Fingerprint: Fingerprint(pub), PublicKey: base64.StdEncoding.EncodeToString(pub), Label: "Dr Test"}
}

func issued(t *testing.T, priv ed25519.PrivateKey, kid string, lines ...LineInput) (Prescription, string) {
	t.Helper()
	p, ls, problems := ParseOrder(Order{Patient: Patient{Name: "Patient A", Age: "34", Sex: "F"}, Lines: lines})
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	rx := Build(Philippines, confirmedPH(), doctor(), p, ls, "", "ORD", kid, time.Date(2026, 12, 1, 10, 0, 0, 0, manila), counter())[0]
	text, err := Sign(rx, priv)
	if err != nil {
		t.Fatal(err)
	}
	return rx, text
}

func TestSignedPrescriptionVerifiesAgainstTheRegisteredKey(t *testing.T) {
	pub, priv, trusted := keys(t)
	rx, text := issued(t, priv, Fingerprint(pub), paracetamol())
	d, err := Decode(text)
	if err != nil {
		t.Fatal(err)
	}
	status, k := Verify(d, []TrustedKey{trusted})
	if status != StatusVerified || k == nil || k.Label != "Dr Test" {
		t.Fatalf("status %s", status)
	}
	if d.Rx.ID != rx.ID || d.Rx.Lines[0] != rx.Lines[0] || d.Rx.Patient != rx.Patient {
		t.Fatal("the decoded prescription differs from what was signed")
	}
	if strings.ContainsAny(text, " \n\r\t\"'") {
		t.Fatal("the QR text must be safe to type through a keyboard-wedge scanner")
	}
}

// Hazard: a forged code that brings its own key reads as genuine.
func TestAForgerysOwnKeyIsNeverTrusted(t *testing.T) {
	_, _, trusted := keys(t)
	forgerPub, forgerPriv, _ := keys(t)
	// The forger signs with their own key but claims the real doctor's key id.
	_, text := issued(t, forgerPriv, trusted.Fingerprint, paracetamol())
	d, _ := Decode(text)
	if status, _ := Verify(d, []TrustedKey{trusted}); status != StatusAltered {
		t.Fatalf("a forgery claiming a registered key id: %s", status)
	}
	// Or under their own key id, which the pharmacy never registered.
	_, text = issued(t, forgerPriv, Fingerprint(forgerPub), paracetamol())
	d, _ = Decode(text)
	if status, k := Verify(d, []TrustedKey{trusted}); status != StatusUnknownSigner || k != nil {
		t.Fatalf("a forgery under an unregistered key: %s", status)
	}
	// With nothing registered at all, nothing verifies.
	if status, _ := Verify(d, nil); status != StatusUnknownSigner {
		t.Fatalf("empty trust list: %s", status)
	}
}

// Hazard: an altered quantity, or a half-scanned code, reads as a prescription.
func TestEveryChangedCharacterIsCaught(t *testing.T) {
	pub, priv, trusted := keys(t)
	_, text := issued(t, priv, Fingerprint(pub), amox())
	d, _ := Decode(text)
	raw := strings.Replace(string(d.JSON), `"q":21`, `"q":91`, 1)
	if raw == string(d.JSON) {
		t.Fatal("test did not find the quantity to alter")
	}
	forged := Prefix + base64.RawURLEncoding.EncodeToString([]byte(raw)) + "." + base64.RawURLEncoding.EncodeToString(d.Signature)
	fd, err := Decode(forged)
	if err != nil {
		t.Fatal(err)
	}
	if status, _ := Verify(fd, []TrustedKey{trusted}); status != StatusAltered {
		t.Fatalf("altered quantity: %s", status)
	}
	// Every truncation fails loudly, at decode or at verify; none verifies.
	for cut := 1; cut < len(text); cut += 7 {
		d, err := Decode(text[:cut])
		if err != nil {
			continue
		}
		if status, _ := Verify(d, []TrustedKey{trusted}); status == StatusVerified {
			t.Fatalf("a code cut at %d of %d verified", cut, len(text))
		}
	}
	if _, err := Decode(strings.ToLower(text)); err == nil || !strings.Contains(err.Error(), "case") {
		t.Fatalf("lower-cased scan: %v", err)
	}
	if _, err := Decode(""); err == nil {
		t.Fatal("empty scan accepted")
	}
	if _, err := Decode("https://example.com/rx/1"); err == nil {
		t.Fatal("a URL accepted as a prescription")
	}
	if _, err := Decode(KeyCard(pub)); err == nil || !strings.Contains(err.Error(), "key card") {
		t.Fatalf("key card scanned as prescription: %v", err)
	}
	// Surrounding whitespace and a scanner's trailing newline are harmless.
	if _, err := Decode("  " + text + "\r\n"); err != nil {
		t.Fatal(err)
	}
}

func TestAnUnknownFormatTagIsRefused(t *testing.T) {
	pub, priv, _ := keys(t)
	rx, _ := issued(t, priv, Fingerprint(pub), paracetamol())
	rx.Format = "openmsme-rx-v9"
	text, _ := Sign(rx, priv)
	if _, err := Decode(text); err == nil {
		t.Fatal("unknown format read")
	}
}

func TestRetiredKeyDoesNotVerify(t *testing.T) {
	pub, priv, trusted := keys(t)
	_, text := issued(t, priv, Fingerprint(pub), paracetamol())
	trusted.RetiredAt = "2026-12-02"
	d, _ := Decode(text)
	if status, _ := Verify(d, []TrustedKey{trusted}); status != StatusRetiredSigner {
		t.Fatalf("retired: %s", status)
	}
}

func TestKeyCardRoundTrip(t *testing.T) {
	pub, _, _ := keys(t)
	back, err := ParseKeyCard("\n" + KeyCard(pub) + " ")
	if err != nil || !back.Equal(pub) {
		t.Fatal(err)
	}
	card := KeyCard(pub)
	if _, err := ParseKeyCard(card[:len(card)-3]); err == nil {
		t.Fatal("a cut-off key card accepted")
	}
	if len(Fingerprint(pub)) != 19 {
		t.Fatal(Fingerprint(pub))
	}
}
