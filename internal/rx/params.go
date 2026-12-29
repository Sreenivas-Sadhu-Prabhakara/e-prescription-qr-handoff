package rx

import (
	"fmt"
	"time"
)

// Every statutory figure the tool uses lives in this file and nowhere else.
//
// How long a prescription may be dispensed is the one number the pharmacy acts
// on that the doctor did not type. It is a parameter the doctor's install holds,
// stamped into every prescription it signs, so a later change of the setting
// cannot make an old prescription read differently (it carries its own).

// Market is the country whose rules a clinic issues under.
type Market string

const (
	India       Market = "IN"
	Philippines Market = "PH"
)

// Label is the market's name for the interface.
func (m Market) Label() string {
	switch m {
	case India:
		return "India"
	case Philippines:
		return "Philippines"
	}
	return string(m)
}

// Valid reports whether m is one of the two markets.
func (m Market) Valid() bool { return m == India || m == Philippines }

// Validity is how many days a prescription stays dispensable, counting the
// day of issue as day one, for the two kinds of prescription the tool issues.
type Validity struct {
	AntimicrobialDays int `json:"antimicrobialDays"`
	OtherDays         int `json:"otherDays"`
	// Basis names the rule the figures came from, or says they are the
	// clinic's own figures. It is stamped into every prescription, so it is
	// kept short: the QR has to stay readable.
	Basis string `json:"basis"`
	// Source is the URL the figures were checked against, empty when none.
	Source string `json:"source"`
	// Sourced is false when no published figure was found and the clinic
	// typed its own.
	Sourced bool `json:"sourced"`
	// ConfirmedAt is when the doctor last confirmed these figures. Issuing
	// is refused until it is set, and changing any figure clears it.
	ConfirmedAt string `json:"confirmedAt,omitempty"`
}

// JAOSource is the copy of the Philippine joint order the figures were read
// from by the catalog's law check of 22 December 2026.
const JAOSource = "https://law.upd.edu.ph/wp-content/uploads/2022/06/DOH-DILG-PHIC-Joint-Administrative-Order-No-2021-0001.pdf"

// DefaultValidity is the starting point for a market. The Philippine figures
// are DOH-DILG-PhilHealth Joint Administrative Order 2021-0001 (written for
// telemedicine consultations). No figure was found for India, so India starts
// at zero, which blocks issuing until the clinic types its own and confirms it.
func DefaultValidity(m Market) Validity {
	if m == Philippines {
		return Validity{
			AntimicrobialDays: 7, OtherDays: 60, Sourced: true, Source: JAOSource,
			Basis: "PH DOH-DILG-PhilHealth JAO 2021-0001 (telemedicine): antimicrobials on their own prescription, 1 week; others 60 days",
		}
	}
	return Validity{
		Basis: "No published validity period found for India: the clinic's own figures, unverified",
	}
}

// Ready says whether prescriptions may be issued under these figures, and if
// not, why not.
func (v Validity) Ready() error {
	if v.AntimicrobialDays < 1 || v.OtherDays < 1 {
		return fmt.Errorf("set how many days a prescription stays valid (Settings) before issuing")
	}
	if v.AntimicrobialDays > 366 || v.OtherDays > 366 {
		return fmt.Errorf("a validity of more than 366 days is refused")
	}
	if v.ConfirmedAt == "" {
		return fmt.Errorf("confirm the validity figures in Settings before issuing: they are stamped into every prescription")
	}
	return nil
}

// Days returns the figure for one kind of prescription.
func (v Validity) Days(k Kind) int {
	if k == KindAntimicrobial {
		return v.AntimicrobialDays
	}
	return v.OtherDays
}

// LastValidDay is the last date a prescription may be dispensed: the day of
// issue counts as day one, so a 7-day prescription issued on the 1st may be
// dispensed through the 7th and not on the 8th. This is the shorter of the
// two readings of "valid for a week", chosen because refusing a patient one
// day early is recoverable and dispensing on an expired prescription is not.
func LastValidDay(issued time.Time, days int) string {
	y, m, d := issued.Date()
	return time.Date(y, m, d+days-1, 0, 0, 0, 0, time.UTC).Format(DateLayout)
}

// DateLayout is how dates travel inside a prescription.
const DateLayout = "2006-01-02"
