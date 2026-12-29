package rx

import (
	"strings"
	"testing"
)

func record(events []Event, e Event) []Event {
	e.Seq = len(events) + 1
	e.RecordedAt = "t"
	return append(events, e)
}

func TestDispenseIsLimitedToWhatIsLeft(t *testing.T) {
	pub, priv, _ := keys(t)
	rx, _ := issued(t, priv, Fingerprint(pub), amox())
	var log []Event

	a := Assess(rx, "2026-12-03", nil, log)
	if len(a.Blocks) != 0 || a.Lines[0].Remaining != 21 || a.Complete {
		t.Fatalf("fresh: %+v", a)
	}
	e, err := Dispense(rx, a, 0, 14, "Pharm One", "partial: out of stock")
	if err != nil {
		t.Fatal(err)
	}
	if e.Prescribed != 21 || e.Generic != "Amoxicillin" || e.Strength != "500 mg" || e.Patient != "Patient A" {
		t.Fatalf("the entry does not snapshot the prescription: %+v", e)
	}
	log = record(log, e)

	a = Assess(rx, "2026-12-04", nil, log)
	if a.Lines[0].Dispensed != 14 || a.Lines[0].Remaining != 7 {
		t.Fatalf("after partial: %+v", a.Lines[0])
	}
	if _, err := Dispense(rx, a, 0, 8, "Pharm One", ""); err == nil || !strings.Contains(err.Error(), "only 7") {
		t.Fatalf("over-dispense: %v", err)
	}
	for _, bad := range []int{0, -3} {
		if _, err := Dispense(rx, a, 0, bad, "Pharm One", ""); err == nil {
			t.Fatalf("quantity %d accepted", bad)
		}
	}
	if _, err := Dispense(rx, a, 0, 1, "  ", ""); err == nil {
		t.Fatal("no pharmacist accepted")
	}
	if _, err := Dispense(rx, a, 3, 1, "P", ""); err == nil {
		t.Fatal("a line that does not exist accepted")
	}
	e, _ = Dispense(rx, a, 0, 7, "Pharm Two", "")
	log = record(log, e)
	a = Assess(rx, "2026-12-04", nil, log)
	if !a.Complete || a.Lines[0].Remaining != 0 {
		t.Fatalf("not complete: %+v", a)
	}
	// The same code scanned again at this counter dispenses nothing more.
	if _, err := Dispense(rx, a, 0, 1, "Pharm One", ""); err == nil || !strings.Contains(err.Error(), "in full") {
		t.Fatalf("second scan: %v", err)
	}
}

// Hazard: dispensing on an expired prescription.
func TestExpiryIsJudgedOnTheDayOfDispensing(t *testing.T) {
	pub, priv, _ := keys(t)
	rx, _ := issued(t, priv, Fingerprint(pub), amox()) // issued 2026-12-01, 7 days
	if a := Assess(rx, "2026-12-07", nil, nil); a.Expired || len(a.Blocks) != 0 {
		t.Fatalf("last valid day blocked: %+v", a.Blocks)
	}
	a := Assess(rx, "2026-12-08", nil, nil)
	if !a.Expired {
		t.Fatal("the day after the last valid day is not expired")
	}
	if _, err := Dispense(rx, a, 0, 1, "P", ""); err == nil || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("dispensed on an expired prescription: %v", err)
	}
	a = Assess(rx, "2026-11-30", nil, nil)
	if !a.NotYetValid {
		t.Fatal("a prescription dated tomorrow is not flagged")
	}
	if _, err := Dispense(rx, a, 0, 1, "P", ""); err == nil {
		t.Fatal("dispensed before the date of issue")
	}
}

// Trap 4 and 16: a void is a new entry, and totals do not depend on the order
// entries were recorded in.
func TestVoidIsAnEntryAndReplayOrderDoesNotMatter(t *testing.T) {
	pub, priv, _ := keys(t)
	rx, _ := issued(t, priv, Fingerprint(pub), amox())
	a := Assess(rx, "2026-12-02", nil, nil)
	var log []Event
	e, _ := Dispense(rx, a, 0, 20, "Pharm One", "") // meant 2: a typing slip
	log = record(log, e)
	e, _ = Dispense(rx, Assess(rx, "2026-12-02", nil, log), 0, 1, "Pharm One", "")
	log = record(log, e)

	v, err := Void(log, 1, "Pharm One", "typed 20 for 2")
	if err != nil {
		t.Fatal(err)
	}
	log = record(log, v)
	if got := Dispensed(log, rx.ID, 0); got != 1 {
		t.Fatalf("after void: %d", got)
	}
	if len(log) != 3 || log[0].Qty != 20 {
		t.Fatal("the original entry was changed or removed")
	}
	reversed := []Event{log[2], log[1], log[0]}
	if Dispensed(reversed, rx.ID, 0) != 1 {
		t.Fatal("replay depends on order")
	}
	if _, err := Void(log, 1, "P", "again"); err == nil {
		t.Fatal("voided twice")
	}
	if _, err := Void(log, 3, "P", "x"); err == nil {
		t.Fatal("a void was voided")
	}
	if _, err := Void(log, 9, "P", "x"); err == nil {
		t.Fatal("a missing entry was voided")
	}
	if _, err := Void(log, 2, "P", " "); err == nil {
		t.Fatal("a void without a reason")
	}
}

func TestACorrectedPrescriptionBlocksTheOneItReplaces(t *testing.T) {
	pub, priv, _ := keys(t)
	old, _ := issued(t, priv, Fingerprint(pub), paracetamol())
	fixed := old
	fixed.ID, fixed.Supersedes = "RX-NEW", old.ID

	var log []Event
	e, _ := Dispense(old, Assess(old, "2026-12-02", nil, nil), 0, 5, "P", "")
	log = record(log, e)

	a := Assess(old, "2026-12-02", []Prescription{old, fixed}, log)
	if len(a.SupersededBy) != 1 || len(a.Blocks) != 1 {
		t.Fatalf("old not blocked: %+v", a)
	}
	b := Assess(fixed, "2026-12-02", []Prescription{old, fixed}, log)
	if len(b.Blocks) != 0 || len(b.ReplacedUsed) != 1 || b.ReplacedUsed[0] != old.ID {
		t.Fatalf("the correction must say the old one was partly dispensed here: %+v", b)
	}

	// Another doctor's prescription cannot cancel this one by naming it.
	other := fixed
	other.KeyID = "SOME-OTHER-KEY"
	if a := Assess(old, "2026-12-02", []Prescription{other}, log); len(a.Blocks) != 0 {
		t.Fatalf("a different signer superseded: %+v", a.Blocks)
	}
}
