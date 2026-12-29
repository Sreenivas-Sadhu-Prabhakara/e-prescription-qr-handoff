package rx

import (
	"errors"
	"fmt"
	"strings"
)

// The pharmacy's dispensing log is append-only. Nothing in it is edited or
// deleted: a wrong entry is voided by a new entry that names it and says why,
// and what is left to dispense is always worked out by replaying the log, never
// kept as a running total that could drift.
//
// The log knows only this pharmacy. With no server there is no way to learn
// that another pharmacy has already dispensed the same prescription; the
// interface says so beside every result.

// EventKind is what an entry records.
type EventKind string

const (
	EventDispense EventKind = "dispense"
	EventVoid     EventKind = "void"
)

// Event is one entry. RecordedAt is the moment it was saved, taken by the
// server. The snapshot fields copy what the prescription said at the time, so
// the log reads the same even if the prescription text is lost.
type Event struct {
	Seq        int       `json:"seq"`
	Kind       EventKind `json:"kind"`
	RecordedAt string    `json:"recordedAt"`
	RxID       string    `json:"rxId"`
	Line       int       `json:"line"`
	Qty        int       `json:"qty"`
	Pharmacist string    `json:"pharmacist"`
	Note       string    `json:"note,omitempty"`
	Voids      int       `json:"voids,omitempty"`

	Patient      string `json:"patient"`
	Generic      string `json:"generic"`
	Strength     string `json:"strength"`
	QtyUnit      string `json:"qtyUnit"`
	Prescribed   int    `json:"prescribed"`
	LastValidDay string `json:"lastValidDay"`
	Doctor       string `json:"doctor"`
	KeyID        string `json:"keyId"`
}

// Voided is the set of entry numbers that a void entry cancels.
func Voided(events []Event) map[int]bool {
	out := map[int]bool{}
	for _, e := range events {
		if e.Kind == EventVoid {
			out[e.Voids] = true
		}
	}
	return out
}

// Dispensed is how much of one line this pharmacy has handed over, from the
// whole log. The order entries were recorded in does not change the answer.
func Dispensed(events []Event, rxID string, line int) int {
	voided := Voided(events)
	n := 0
	for _, e := range events {
		if e.Kind == EventDispense && e.RxID == rxID && e.Line == line && !voided[e.Seq] {
			n += e.Qty
		}
	}
	return n
}

// LineState is one medicine at the counter.
type LineState struct {
	Line       Line   `json:"line"`
	Strength   string `json:"strength"`
	Dose       string `json:"dose"`
	Frequency  string `json:"frequency"`
	Duration   string `json:"duration"`
	QtyText    string `json:"qtyText"`
	Prescribed int    `json:"prescribed"`
	Dispensed  int    `json:"dispensed"`
	Remaining  int    `json:"remaining"`
}

// Assessment is everything the pharmacist needs about a verified prescription
// on a given day.
type Assessment struct {
	Today        string      `json:"today"`
	Expired      bool        `json:"expired"`
	NotYetValid  bool        `json:"notYetValid"`
	SupersededBy []string    `json:"supersededBy"`
	Replaces     []string    `json:"replaces"`
	ReplacedUsed []string    `json:"replacedUsed"`
	Lines        []LineState `json:"lines"`
	Complete     bool        `json:"complete"`
	Blocks       []string    `json:"blocks"`
}

// Assess judges a verified prescription against today's date and this
// pharmacy's records. known holds every other verified prescription this
// pharmacy has scanned; only those from the same signing key can supersede.
func Assess(p Prescription, today string, known []Prescription, events []Event) Assessment {
	a := Assessment{Today: today, SupersededBy: []string{}, Replaces: []string{}, ReplacedUsed: []string{}, Blocks: []string{}}
	issuedDay := p.Issued
	if len(issuedDay) >= 10 {
		issuedDay = issuedDay[:10]
	}
	if today > p.LastValidDay {
		a.Expired = true
		a.Blocks = append(a.Blocks, fmt.Sprintf("expired: the last day it could be dispensed was %s (%d days counting the day of issue)", p.LastValidDay, p.ValidDays))
	}
	if today < issuedDay {
		a.NotYetValid = true
		a.Blocks = append(a.Blocks, fmt.Sprintf("dated %s, after today (%s): check the clock on this machine and on the doctor's", issuedDay, today))
	}
	for _, k := range known {
		if k.KeyID != p.KeyID || k.ID == p.ID {
			continue
		}
		if k.Supersedes == p.ID {
			a.SupersededBy = append(a.SupersededBy, k.ID)
			a.Blocks = append(a.Blocks, "replaced by the doctor's corrected prescription "+k.ID+": dispense from that one")
		}
		if p.Supersedes == k.ID {
			for i := range k.Lines {
				if Dispensed(events, k.ID, i) > 0 {
					a.ReplacedUsed = append(a.ReplacedUsed, k.ID)
					break
				}
			}
		}
	}
	if p.Supersedes != "" {
		a.Replaces = append(a.Replaces, p.Supersedes)
	}
	a.Complete = true
	for i, l := range p.Lines {
		d := Dispensed(events, p.ID, i)
		rem := l.Qty - d
		if rem < 0 {
			rem = 0
		}
		if rem > 0 {
			a.Complete = false
		}
		a.Lines = append(a.Lines, LineState{
			Line: l, Strength: l.StrengthText(), Dose: l.DoseText(), Frequency: l.Frequency(), Duration: l.Duration(),
			QtyText: l.QtyText(), Prescribed: l.Qty, Dispensed: d, Remaining: rem,
		})
	}
	return a
}

// Dispense checks a dispensing request against the assessment and returns
// the entry to append. qty must be whole and no more than what is left.
func Dispense(p Prescription, a Assessment, line, qty int, pharmacist, note string) (Event, error) {
	pharmacist = clean(pharmacist)
	if pharmacist == "" {
		return Event{}, errors.New("type the name of the pharmacist dispensing")
	}
	if line < 0 || line >= len(p.Lines) {
		return Event{}, fmt.Errorf("the prescription has no line %d", line+1)
	}
	if len(a.Blocks) > 0 {
		return Event{}, errors.New("cannot dispense: " + strings.Join(a.Blocks, "; "))
	}
	rem := a.Lines[line].Remaining
	if qty < 1 {
		return Event{}, errors.New("the quantity to dispense must be at least 1")
	}
	if qty > rem {
		l := p.Lines[line]
		if rem == 0 {
			return Event{}, fmt.Errorf("%s has already been dispensed in full here (%d %s)", l.Generic, l.Qty, l.QtyUnit)
		}
		return Event{}, fmt.Errorf("only %d %s of %s is left to dispense on this prescription; %d was asked for", rem, l.QtyUnit, l.Generic, qty)
	}
	l := p.Lines[line]
	return Event{
		Kind: EventDispense, RxID: p.ID, Line: line, Qty: qty, Pharmacist: pharmacist, Note: clean(note),
		Patient: p.Patient.Name, Generic: l.Generic, Strength: l.StrengthText(), QtyUnit: l.QtyUnit,
		Prescribed: l.Qty, LastValidDay: p.LastValidDay, Doctor: p.Doctor.Name, KeyID: p.KeyID,
	}, nil
}

// Void builds the entry that cancels an earlier dispensing entry.
func Void(events []Event, seq int, pharmacist, reason string) (Event, error) {
	pharmacist, reason = clean(pharmacist), clean(reason)
	if pharmacist == "" || reason == "" {
		return Event{}, errors.New("a void needs the pharmacist's name and the reason")
	}
	for _, e := range events {
		if e.Seq != seq {
			continue
		}
		if e.Kind != EventDispense {
			return Event{}, fmt.Errorf("entry %d is itself a void and cannot be voided", seq)
		}
		if Voided(events)[seq] {
			return Event{}, fmt.Errorf("entry %d is already voided", seq)
		}
		v := e
		v.Kind, v.Voids, v.Pharmacist, v.Note, v.Seq, v.RecordedAt = EventVoid, seq, pharmacist, reason, 0, ""
		return v, nil
	}
	return Event{}, fmt.Errorf("there is no entry %d", seq)
}
