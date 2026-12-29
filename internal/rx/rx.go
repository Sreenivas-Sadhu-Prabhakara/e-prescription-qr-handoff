// Package rx is the whole of the prescription logic: what a structured
// prescription holds, how an order is checked and split, how it is signed into
// the text a QR carries, how a pharmacy verifies that text, and how the
// pharmacy's dispensing log is replayed into what is left to dispense. It has no
// I/O; the server and the store call it.
package rx

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// Class is what the doctor says a medicine is. The tool holds no drug data and
// cannot tell an antibiotic from a vitamin: the doctor chooses, every line,
// with no default, and the pharmacist sees the choice.
type Class string

const (
	ClassOther         Class = "other"
	ClassAntimicrobial Class = "antimicrobial"
	// ClassControlled covers dangerous drugs, narcotics, psychotropics and
	// India's Schedule X. The tool refuses to issue them at all.
	ClassControlled Class = "controlled"
)

// Kind is which of the two prescriptions a line ends up on.
type Kind string

const (
	KindAntimicrobial Kind = "antimicrobial"
	KindGeneral       Kind = "general"
)

// Doctor is who signs. Held on the doctor's install and copied into every
// prescription, so the pharmacy sees exactly what was signed.
type Doctor struct {
	Name          string `json:"n"`
	Qualification string `json:"q,omitempty"`
	RegNo         string `json:"r"`
	Council       string `json:"c,omitempty"`
	PTR           string `json:"p,omitempty"`
	Clinic        string `json:"cl,omitempty"`
	Address       string `json:"a,omitempty"`
	Phone         string `json:"ph,omitempty"`
}

// Patient is who the medicine is for.
type Patient struct {
	Name string `json:"n"`
	Age  string `json:"a,omitempty"`
	Sex  string `json:"s,omitempty"`
}

// Line is one medicine. Strength and dose are stored in thousandths so they
// are exact; quantity is a whole count of the unit it is dispensed in.
type Line struct {
	Generic      string `json:"g"`
	Brand        string `json:"b,omitempty"`
	Class        Class  `json:"c"`
	Strength     int64  `json:"s"`
	StrengthUnit string `json:"su"`
	Form         string `json:"f"`
	Route        string `json:"r,omitempty"`
	Dose         int64  `json:"d"`
	DoseUnit     string `json:"du"`
	PerDay       int    `json:"pd"`
	Days         int    `json:"dy"`
	Qty          int    `json:"q"`
	QtyUnit      string `json:"qu"`
	Note         string `json:"n,omitempty"`
}

// Prescription is exactly what is signed and carried in the QR. Short JSON
// names keep the symbol small enough to scan from a phone.
type Prescription struct {
	Format       string  `json:"fmt"`
	ID           string  `json:"id"`
	Order        string  `json:"o"`
	Part         int     `json:"pt"`
	Parts        int     `json:"pts"`
	Market       Market  `json:"m"`
	Kind         Kind    `json:"k"`
	Issued       string  `json:"t"`
	LastValidDay string  `json:"vt"`
	ValidDays    int     `json:"vd"`
	ValidBasis   string  `json:"vb"`
	Supersedes   string  `json:"sup,omitempty"`
	KeyID        string  `json:"kid"`
	Doctor       Doctor  `json:"dr"`
	Patient      Patient `json:"pa"`
	Lines        []Line  `json:"l"`
}

// FormatTag versions the signed JSON. A reader that meets another tag refuses
// it rather than guessing what the fields mean.
const FormatTag = "openmsme-rx-v1"

// ---------- the order the doctor types ----------

// LineInput is one medicine as typed: every number is the text in the box,
// parsed here and nowhere else.
type LineInput struct {
	Generic      string `json:"generic"`
	Brand        string `json:"brand"`
	Class        string `json:"class"`
	Strength     string `json:"strength"`
	StrengthUnit string `json:"strengthUnit"`
	Form         string `json:"form"`
	Route        string `json:"route"`
	Dose         string `json:"dose"`
	DoseUnit     string `json:"doseUnit"`
	PerDay       string `json:"perDay"`
	Days         string `json:"days"`
	Qty          string `json:"qty"`
	QtyUnit      string `json:"qtyUnit"`
	Note         string `json:"note"`
}

// Order is the whole form.
type Order struct {
	Patient    Patient     `json:"patient"`
	Lines      []LineInput `json:"lines"`
	Supersedes string      `json:"supersedes"`
}

// StrengthUnits is the closed list of strength units. "units" is spelled out
// and micrograms are "mcg", because "U" and "µg" are the classic misreads.
var StrengthUnits = []string{"mg", "mcg", "g", "mL", "mg/mL", "mg/5 mL", "mcg/mL", "%", "units", "units/mL", "mg/g"}

// MaxLines keeps one prescription inside a QR a phone can read.
const MaxLines = 8

const maxField = 80

// Problem is one thing wrong with the order, tied to a line (or -1).
type Problem struct {
	Line    int    `json:"line"`
	Field   string `json:"field"`
	Message string `json:"message"`
}

// Warning is something the doctor must look at and confirm before issuing.
type Warning struct {
	Line    int    `json:"line"`
	Message string `json:"message"`
}

func clean(s string) string { return strings.Join(strings.Fields(s), " ") }

// unitKey compares units typed two ways: "Tablets", "tablet ", "TAB." are one.
func unitKey(s string) string {
	s = strings.ToLower(clean(s))
	s = strings.TrimSuffix(s, ".")
	s = strings.TrimSuffix(s, "s")
	switch s {
	case "tab":
		return "tablet"
	case "cap":
		return "capsule"
	case "ml":
		return "ml"
	}
	return s
}

// ParseOrder checks every field and returns the lines in exact form. It
// collects every problem rather than stopping at the first, so the doctor fixes
// the form in one pass.
func ParseOrder(o Order) (Patient, []Line, []Problem) {
	var problems []Problem
	add := func(line int, field, format string, args ...any) {
		problems = append(problems, Problem{Line: line, Field: field, Message: fmt.Sprintf(format, args...)})
	}
	text := func(line int, field, value string, required bool) string {
		v := clean(value)
		if required && v == "" {
			add(line, field, "this is required")
		}
		if utf8.RuneCountInString(v) > maxField {
			add(line, field, "keep this under %d characters", maxField)
		}
		return v
	}

	p := Patient{Name: text(-1, "patientName", o.Patient.Name, true), Age: text(-1, "patientAge", o.Patient.Age, false), Sex: text(-1, "patientSex", o.Patient.Sex, false)}
	switch p.Sex {
	case "", "F", "M", "Other":
	default:
		add(-1, "patientSex", "choose F, M or Other, or leave it blank")
	}

	if len(o.Lines) == 0 {
		add(-1, "lines", "add at least one medicine")
	}
	if len(o.Lines) > MaxLines {
		add(-1, "lines", "at most %d medicines on one order, so the QR stays readable; write a second order for the rest", MaxLines)
	}

	var lines []Line
	for i, in := range o.Lines {
		l := Line{
			Generic: text(i, "generic", in.Generic, true),
			Brand:   text(i, "brand", in.Brand, false),
			Form:    text(i, "form", in.Form, true),
			Route:   text(i, "route", in.Route, false),
			Note:    text(i, "note", in.Note, false),
		}
		switch Class(in.Class) {
		case ClassOther, ClassAntimicrobial:
			l.Class = Class(in.Class)
		case ClassControlled:
			add(i, "class", "this tool does not issue prescriptions for dangerous drugs, narcotics, psychotropics or Schedule X medicines; use the paper prescription your regulator requires")
		case "":
			add(i, "class", "say whether this is an antibiotic, anti-infective or antiviral; the tool cannot tell from the name")
		default:
			add(i, "class", "unknown class %q", in.Class)
		}

		if v, err := ParseDecimal(in.Strength); err != nil {
			add(i, "strength", "%s", err)
		} else if v == 0 {
			add(i, "strength", "strength cannot be zero")
		} else {
			l.Strength = v
		}
		l.StrengthUnit = clean(in.StrengthUnit)
		if !contains(StrengthUnits, l.StrengthUnit) {
			add(i, "strengthUnit", "choose a strength unit from the list")
		}

		if v, err := ParseDecimal(in.Dose); err != nil {
			add(i, "dose", "%s", err)
		} else if v == 0 {
			add(i, "dose", "dose cannot be zero")
		} else {
			l.Dose = v
		}
		l.DoseUnit = text(i, "doseUnit", in.DoseUnit, true)

		if n, err := ParseCount(in.PerDay, 24); err != nil {
			add(i, "perDay", "%s", err)
		} else {
			l.PerDay = n
		}
		if n, err := ParseCount(in.Days, 366); err != nil {
			add(i, "days", "%s", err)
		} else {
			l.Days = n
		}
		if n, err := ParseCount(in.Qty, 100000); err != nil {
			add(i, "qty", "%s", err)
		} else if n == 0 {
			add(i, "qty", "quantity cannot be zero")
		} else {
			l.Qty = n
		}
		l.QtyUnit = text(i, "qtyUnit", in.QtyUnit, true)
		lines = append(lines, l)
	}

	// The same medicine typed twice ("Amoxicillin" and "amoxicillin ") would be
	// dispensed twice.
	seen := map[string]int{}
	for i, l := range lines {
		key := strings.ToLower(strings.Map(func(r rune) rune {
			if r == ' ' || r == '-' || r == '.' || r == ',' {
				return -1
			}
			return r
		}, l.Generic)) + "|" + FormatMilli(l.Strength) + unitKey(l.StrengthUnit)
		if j, ok := seen[key]; ok && l.Generic != "" {
			add(i, "generic", "the same medicine and strength as line %d; combine them into one line", j+1)
		}
		seen[key] = i
	}
	return p, lines, problems
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// Warnings are checks that do not stop an order but must be confirmed. The
// main one: when the dose is counted in the same unit the medicine is
// dispensed in, the quantity should equal dose x times a day x days. A typed
// 100 against a computed 10 is the extra zero a pharmacist would otherwise
// dispense.
func Warnings(lines []Line) []Warning {
	var out []Warning
	for i, l := range lines {
		if l.PerDay == 0 || l.Days == 0 {
			out = append(out, Warning{Line: i, Message: fmt.Sprintf("line %d (%s): no times-a-day or no number of days, so the quantity %d %s cannot be checked against the dose", i+1, l.Generic, l.Qty, l.QtyUnit)})
			continue
		}
		if unitKey(l.DoseUnit) != unitKey(l.QtyUnit) {
			out = append(out, Warning{Line: i, Message: fmt.Sprintf("line %d (%s): the dose is in %q and the quantity in %q, so the quantity cannot be checked against the dose", i+1, l.Generic, l.DoseUnit, l.QtyUnit)})
			continue
		}
		want := (l.Dose*int64(l.PerDay)*int64(l.Days) + 999) / 1000
		if int64(l.Qty) != want {
			out = append(out, Warning{Line: i, Message: fmt.Sprintf("line %d (%s): quantity is %d but %s %s x %d a day x %d days = %d", i+1, l.Generic, l.Qty, FormatMilli(l.Dose), l.DoseUnit, l.PerDay, l.Days, want)})
		}
	}
	return out
}

// Plan splits the lines into the prescriptions that will be issued:
// antibiotics, anti-infectives and antivirals on one, everything else on the
// other, each with its own validity. The Philippine joint order requires the
// split; for India it is kept as a safety choice so one validity never covers
// both.
func Plan(lines []Line) [][]Line {
	var anti, other []Line
	for _, l := range lines {
		if l.Class == ClassAntimicrobial {
			anti = append(anti, l)
		} else {
			other = append(other, l)
		}
	}
	var out [][]Line
	if len(anti) > 0 {
		out = append(out, anti)
	}
	if len(other) > 0 {
		out = append(out, other)
	}
	return out
}

// DoctorProblems lists what the signer's profile is missing.
func DoctorProblems(d Doctor) []Problem {
	var out []Problem
	if clean(d.Name) == "" {
		out = append(out, Problem{Line: -1, Field: "doctorName", Message: "the doctor's name is required on every prescription (Settings)"})
	}
	if clean(d.RegNo) == "" {
		out = append(out, Problem{Line: -1, Field: "doctorRegNo", Message: "the doctor's registration or licence number is required on every prescription (Settings)"})
	}
	for name, v := range map[string]string{"name": d.Name, "qualification": d.Qualification, "registration number": d.RegNo, "council": d.Council, "PTR": d.PTR, "clinic": d.Clinic, "address": d.Address, "phone": d.Phone} {
		if utf8.RuneCountInString(v) > 120 {
			out = append(out, Problem{Line: -1, Field: "doctor", Message: "the doctor's " + name + " is longer than 120 characters"})
		}
	}
	return out
}

// Build turns a checked order into the prescriptions to sign. ids supplies one
// fresh identifier per prescription; now is the moment of issue, taken by the
// server, never typed.
func Build(m Market, v Validity, d Doctor, p Patient, lines []Line, supersedes, order, keyID string, now time.Time, ids func() string) []Prescription {
	parts := Plan(lines)
	out := make([]Prescription, 0, len(parts))
	for i, part := range parts {
		kind := KindGeneral
		if part[0].Class == ClassAntimicrobial {
			kind = KindAntimicrobial
		}
		days := v.Days(kind)
		out = append(out, Prescription{
			Format: FormatTag, ID: ids(), Order: order, Part: i + 1, Parts: len(parts),
			Market: m, Kind: kind, Issued: now.Format(time.RFC3339),
			LastValidDay: LastValidDay(now, days), ValidDays: days, ValidBasis: v.Basis,
			Supersedes: clean(supersedes), KeyID: keyID, Doctor: d, Patient: p, Lines: part,
		})
	}
	return out
}

// Frequency renders times a day for people.
func (l Line) Frequency() string {
	switch l.PerDay {
	case 0:
		return "as directed"
	case 1:
		return "once a day"
	case 2:
		return "twice a day"
	}
	return fmt.Sprintf("%d times a day", l.PerDay)
}

// Duration renders the number of days.
func (l Line) Duration() string {
	switch l.Days {
	case 0:
		return "no fixed duration"
	case 1:
		return "for 1 day"
	}
	return fmt.Sprintf("for %d days", l.Days)
}

// QtyText is the quantity as a pharmacist must read it: numerals and words.
func (l Line) QtyText() string {
	return fmt.Sprintf("%d (%s) %s", l.Qty, Words(l.Qty), l.QtyUnit)
}

// StrengthText is the strength with its unit.
func (l Line) StrengthText() string { return FormatMilli(l.Strength) + " " + l.StrengthUnit }

// DoseText is one administration.
func (l Line) DoseText() string { return FormatMilli(l.Dose) + " " + l.DoseUnit }

// Input renders the line back into the form, for a corrected reissue. Every
// number goes back through the same parser, so it must read as itself.
func (l Line) Input() LineInput {
	return LineInput{
		Generic: l.Generic, Brand: l.Brand, Class: string(l.Class),
		Strength: FormatMilli(l.Strength), StrengthUnit: l.StrengthUnit, Form: l.Form, Route: l.Route,
		Dose: FormatMilli(l.Dose), DoseUnit: l.DoseUnit,
		PerDay: fmt.Sprint(l.PerDay), Days: fmt.Sprint(l.Days), Qty: fmt.Sprint(l.Qty), QtyUnit: l.QtyUnit, Note: l.Note,
	}
}
