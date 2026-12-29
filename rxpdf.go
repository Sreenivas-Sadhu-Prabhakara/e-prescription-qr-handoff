package main

import (
	"fmt"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/e-prescription-qr-handoff/internal/pdf"
	"github.com/sreenivas-sadhu-prabhakara/e-prescription-qr-handoff/internal/qr"
	"github.com/sreenivas-sadhu-prabhakara/e-prescription-qr-handoff/internal/rx"
)

// The printed page is a copy for the patient to carry. The signed QR on it is
// the record a pharmacy dispenses from; the words around it say so.

const sigNote = "Signed with an Ed25519 key held on the doctor's own computer. This is not a certifying-authority digital signature (India: IT Act 2000; Philippines: RA 8792). Check whether your regulator requires one; sign by hand on the line above if so."

func issuedAt(p rx.Prescription) string {
	t, err := time.Parse(time.RFC3339, p.Issued)
	if err != nil {
		return p.Issued
	}
	return t.Format("2 Jan 2006, 15:04 (UTC-07:00)")
}

func niceDay(day string) string {
	t, err := time.Parse(rx.DateLayout, day)
	if err != nil {
		return day
	}
	return t.Format("Mon 2 Jan 2006")
}

func banner(p rx.Prescription) string {
	if p.Kind == rx.KindAntimicrobial {
		return fmt.Sprintf("ANTIBIOTIC / ANTI-INFECTIVE / ANTIVIRAL - dispense on or before %s (%d days)", niceDay(p.LastValidDay), p.ValidDays)
	}
	return fmt.Sprintf("Dispense on or before %s (%d days)", niceDay(p.LastValidDay), p.ValidDays)
}

func lineText(i int, l rx.Line) (head, dose, qty string) {
	head = fmt.Sprintf("%d. %s %s %s", i+1, l.Generic, l.StrengthText(), l.Form)
	if l.Brand != "" {
		head += " (" + l.Brand + ")"
	}
	dose = "Take " + l.DoseText() + ", " + l.Frequency() + ", " + l.Duration()
	if l.Route != "" {
		dose += ", " + l.Route
	}
	qty = "Quantity: " + l.QtyText()
	return
}

// prescriptionPDF lays out one prescription on A4. It refuses rather than
// print a name it cannot spell: the built-in PDF fonts have no Devanagari,
// for one, and a "?" in a medicine name is a misread waiting to happen.
func prescriptionPDF(is Issued) ([]byte, error) {
	p := is.Rx
	d, pt := p.Doctor, p.Patient
	all := []string{d.Name, d.Qualification, d.RegNo, d.Council, d.PTR, d.Clinic, d.Address, d.Phone, pt.Name, pt.Age, pt.Sex}
	for _, l := range p.Lines {
		all = append(all, l.Generic, l.Brand, l.Form, l.Route, l.DoseUnit, l.QtyUnit, l.Note, l.StrengthUnit)
	}
	for _, s := range all {
		if err := pdf.Printable(s); err != nil {
			return nil, fmt.Errorf("%v (in %q). Use Print instead, which prints every character", err, s)
		}
	}
	code, err := qr.Encode(is.Text)
	if err != nil {
		return nil, err
	}

	doc := pdf.New()
	const left, right = 48.0, pdf.PageW - 48
	y := 60.0
	clinic := d.Clinic
	if clinic == "" {
		clinic = d.Name
	}
	doc.Text(left, y, 15, pdf.HelveticaBold, clinic)
	doc.TextRight(right, y, 11, pdf.HelveticaBold, "e-Prescription")
	y += 15
	if d.Address != "" {
		doc.Text(left, y, 9, pdf.Helvetica, d.Address)
	}
	doc.TextRight(right, y, 9, pdf.Courier, p.ID)
	y += 12
	if d.Phone != "" {
		doc.Text(left, y, 9, pdf.Helvetica, "Tel. "+d.Phone)
	}
	if p.Parts > 1 {
		doc.TextRight(right, y, 9, pdf.Helvetica, fmt.Sprintf("Part %d of %d of order %s", p.Part, p.Parts, p.Order))
	}
	y += 18
	who := d.Name
	if d.Qualification != "" {
		who += ", " + d.Qualification
	}
	doc.Text(left, y, 11, pdf.HelveticaBold, who)
	y += 13
	reg := "Registration / licence no. " + d.RegNo
	if d.Council != "" {
		reg += " (" + d.Council + ")"
	}
	if d.PTR != "" {
		reg += "   PTR no. " + d.PTR
	}
	doc.Text(left, y, 9, pdf.Helvetica, reg)
	y += 10
	doc.Line(left, y, right, y, 0.8)

	y += 18
	patient := "Patient: " + pt.Name
	if pt.Age != "" {
		patient += "   Age: " + pt.Age
	}
	if pt.Sex != "" {
		patient += "   Sex: " + pt.Sex
	}
	doc.Text(left, y, 10, pdf.Helvetica, patient)
	doc.TextRight(right, y, 9, pdf.Helvetica, "Issued "+issuedAt(p))
	y += 16
	doc.Gray(0.92)
	doc.Rect(left, y-11, right-left, 17, true)
	doc.Gray(0)
	doc.Text(left+6, y+1, 9.5, pdf.HelveticaBold, banner(p))
	y += 26
	if p.Supersedes != "" {
		doc.Text(left, y, 9, pdf.HelveticaBold, "This corrects and replaces prescription "+p.Supersedes+", which must not be dispensed.")
		y += 16
	}

	doc.Text(left, y, 16, pdf.HelveticaBold, "Rx")
	y += 18
	for i, l := range p.Lines {
		head, dose, qty := lineText(i, l)
		doc.Text(left, y, 11, pdf.HelveticaBold, head)
		y += 13
		doc.Text(left+14, y, 10, pdf.Helvetica, dose)
		y += 13
		doc.Text(left+14, y, 10, pdf.HelveticaBold, qty)
		y += 13
		if l.Note != "" {
			for _, w := range pdf.Wrap(pdf.Helvetica, 9, right-left-14, "Note: "+l.Note) {
				doc.Text(left+14, y, 9, pdf.Helvetica, w)
				y += 11
			}
		}
		y += 6
	}

	// The QR, drawn as squares so nothing needs embedding.
	y += 6
	side := 170.0
	quiet := 4
	n := code.Size + 2*quiet
	m := side / float64(n)
	for row := 0; row < code.Size; row++ {
		for col := 0; col < code.Size; col++ {
			if code.Dark(col, row) {
				doc.Rect(left+float64(col+quiet)*m, y+float64(row+quiet)*m, m+0.02, m+0.02, true)
			}
		}
	}
	tx := left + side + 16
	ty := y + 18
	for _, para := range []string{
		"For the pharmacy: scan this code with the Open MSME e-Prescription QR Handoff tool. It shows the exact medicine, dose and quantity, and checks the doctor's signature against the key you registered.",
		"Doctor's key fingerprint: " + p.KeyID,
		"The printed words are a copy. If they ever differ from what the code shows, the code is what the doctor signed.",
		"Anyone who scans this code can read the patient's name and medicines. Keep it as private as a paper prescription.",
	} {
		for _, w := range pdf.Wrap(pdf.Helvetica, 8.5, right-tx, para) {
			doc.Text(tx, ty, 8.5, pdf.Helvetica, w)
			ty += 10.5
		}
		ty += 5
	}
	y += side + 30
	doc.Line(right-200, y, right, y, 0.6)
	doc.Text(right-200, y+11, 8.5, pdf.Helvetica, "Doctor's signature")
	y += 30
	for _, w := range pdf.Wrap(pdf.Helvetica, 7.5, right-left, sigNote+" Validity rule stamped at issue: "+p.ValidBasis) {
		doc.Text(left, y, 7.5, pdf.Helvetica, w)
		y += 9
	}
	if y > pdf.PageH-20 {
		return nil, fmt.Errorf("this prescription does not fit on one page: split the order")
	}
	return doc.Bytes(), nil
}
