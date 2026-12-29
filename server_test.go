package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/e-prescription-qr-handoff/internal/rx"
)

type install struct {
	t     *testing.T
	srv   *Server
	store *Store
	clock time.Time
}

func newInstall(t *testing.T, dir string) *install {
	t.Helper()
	store, err := OpenStore(filepath.Join(dir, "data.json"))
	if err != nil {
		t.Fatal(err)
	}
	in := &install{t: t, store: store, clock: time.Date(2026, 12, 1, 10, 0, 0, 0, time.FixedZone("PHT", 8*3600))}
	in.srv = NewServer(store, fs.FS(fstest.MapFS{"index.html": {Data: []byte("ui")}}))
	in.srv.now = func() time.Time { return in.clock }
	return in
}

func (in *install) call(method, path string, body any) (int, map[string]any, []byte) {
	in.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Host = "127.0.0.1:20254" // the address the tool is opened at
	rec := httptest.NewRecorder()
	in.srv.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out, rec.Body.Bytes()
}

func (in *install) must(method, path string, body any) map[string]any {
	in.t.Helper()
	code, out, raw := in.call(method, path, body)
	if code != http.StatusOK {
		in.t.Fatalf("%s %s: %d %s", method, path, code, raw)
	}
	return out
}

func setUpClinic(t *testing.T, in *install) {
	in.must("PUT", "/api/settings", map[string]any{"market": "PH", "doctor": map[string]string{"n": "Dr Test Example", "r": "0000000", "p": "PTR-1", "cl": "Test Clinic"}})
	in.must("POST", "/api/validity/confirm", nil)
}

func order(lines ...rx.LineInput) map[string]any {
	return map[string]any{"order": rx.Order{Patient: rx.Patient{Name: "Patient A", Age: "34", Sex: "F"}, Lines: lines}}
}

func amoxIn() rx.LineInput {
	return rx.LineInput{Generic: "Amoxicillin", Class: "antimicrobial", Strength: "500", StrengthUnit: "mg", Form: "capsule",
		Dose: "1", DoseUnit: "capsule", PerDay: "3", Days: "7", Qty: "21", QtyUnit: "capsules"}
}

func paraIn() rx.LineInput {
	return rx.LineInput{Generic: "Paracetamol", Class: "other", Strength: "500", StrengthUnit: "mg", Form: "tablet",
		Dose: "1", DoseUnit: "tablet", PerDay: "3", Days: "5", Qty: "15", QtyUnit: "tablets"}
}

func TestIssuingIsBlockedUntilDoctorAndValidityAreSet(t *testing.T) {
	in := newInstall(t, t.TempDir())
	code, out, _ := in.call("POST", "/api/issue", order(paraIn()))
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("issued with no doctor and unconfirmed validity: %d", code)
	}
	blocking := out["preview"].(map[string]any)["blocking"].([]any)
	if len(blocking) != 3 { // name, registration number, validity
		t.Fatalf("blocking: %v", blocking)
	}
	// India starts with no figures at all.
	in.must("PUT", "/api/settings", map[string]any{"market": "IN", "doctor": map[string]string{"n": "Dr A", "r": "1"}})
	if _, err := os.Stat(in.store.KeyPath()); err == nil {
		t.Fatal("a key was made before anything was issued")
	}
	code, _, _ = in.call("POST", "/api/validity/confirm", nil)
	if code == http.StatusOK {
		t.Fatal("confirmed India figures that were never set")
	}
	in.must("PUT", "/api/validity", map[string]string{"antimicrobialDays": "5", "otherDays": "30"})
	if code, _, _ = in.call("POST", "/api/issue", order(paraIn())); code == http.StatusOK {
		t.Fatal("issued before the figures were confirmed")
	}
	in.must("POST", "/api/validity/confirm", nil)
	in.must("POST", "/api/issue", order(paraIn()))
	// Changing a figure needs confirming again.
	in.must("PUT", "/api/validity", map[string]string{"antimicrobialDays": "5", "otherDays": "31"})
	if code, _, _ = in.call("POST", "/api/issue", order(paraIn())); code == http.StatusOK {
		t.Fatal("issued under a changed, unconfirmed figure")
	}
}

func TestQuantityWarningMustBeConfirmed(t *testing.T) {
	in := newInstall(t, t.TempDir())
	setUpClinic(t, in)
	l := paraIn()
	l.Qty = "150"
	code, out, _ := in.call("POST", "/api/issue", order(l))
	if code != http.StatusConflict {
		t.Fatalf("an unconfirmed quantity mismatch was issued: %d", code)
	}
	if !strings.Contains(string(mustJSON(out)), "= 15") {
		t.Fatalf("warning does not show the computed quantity: %v", out)
	}
	body := order(l)
	body["confirmWarnings"] = true
	in.must("POST", "/api/issue", body)
}

func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }

// The whole handoff across two installs: a clinic and a pharmacy.
func TestClinicToPharmacyHandoff(t *testing.T) {
	clinic := newInstall(t, t.TempDir())
	pharmacy := newInstall(t, t.TempDir())
	setUpClinic(t, clinic)

	out := clinic.must("POST", "/api/issue", order(paraIn(), amoxIn()))
	ids := out["ids"].([]any)
	if len(ids) != 2 {
		t.Fatalf("expected the antibiotic split off: %v", ids)
	}
	antiID := ids[0].(string)
	is, _ := clinic.srv.issued(antiID)
	if is.Rx.Kind != rx.KindAntimicrobial || is.Rx.LastValidDay != "2026-12-07" {
		t.Fatalf("first part: %+v", is.Rx)
	}
	raw, err := os.ReadFile(clinic.store.Path())
	if err != nil || bytes.Contains(raw, []byte("PRIVATE")) {
		t.Fatal(err)
	}
	seed, _ := os.ReadFile(clinic.store.KeyPath())
	if bytes.Contains(raw, bytes.TrimSpace(seed)) {
		t.Fatal("the private key was written into the data file")
	}
	if info, _ := os.Stat(clinic.store.KeyPath()); info.Mode().Perm() != 0o600 {
		t.Fatalf("key file mode %v", info.Mode().Perm())
	}

	// The QR and the PDF exist and the PDF carries no patient name in its file name.
	_, _, svg := clinic.call("GET", "/api/rx/"+antiID+"/qr.svg", nil)
	if !bytes.HasPrefix(svg, []byte("<svg")) {
		t.Fatal("no QR")
	}
	req := httptest.NewRequest("GET", "/api/rx/"+antiID+"/pdf", nil)
	req.Host = "127.0.0.1:20254"
	rec := httptest.NewRecorder()
	clinic.srv.ServeHTTP(rec, req)
	if rec.Code != 200 || !bytes.HasPrefix(rec.Body.Bytes(), []byte("%PDF")) || strings.Contains(rec.Header().Get("Content-Disposition"), "Patient") {
		t.Fatalf("pdf: %d %s", rec.Code, rec.Header().Get("Content-Disposition"))
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte("21 \\(twenty-one\\) capsules")) {
		t.Fatal("the PDF does not spell the quantity out")
	}
	_, _, page := clinic.call("GET", "/print/"+antiID, nil)
	if !bytes.Contains(page, []byte("21 (twenty-one) capsules")) || bytes.Contains(page, []byte("style=")) {
		t.Fatal("print page")
	}

	// The pharmacy has not registered the doctor: nothing is shown as verified.
	scan := pharmacy.must("POST", "/api/scan", map[string]string{"text": is.Text})
	if scan["status"] != string(rx.StatusUnknownSigner) || scan["rx"] != nil || scan["assessment"] != nil {
		t.Fatalf("unknown signer: %v", scan)
	}
	if code, _, _ := pharmacy.call("POST", "/api/dispense", map[string]any{"rxId": antiID, "line": 0, "qty": "1", "pharmacist": "P"}); code == 200 {
		t.Fatal("dispensed from an unverified prescription")
	}

	// Register the key: the fingerprint comparison is not optional.
	card := clinic.must("GET", "/api/state", nil)["keyCard"].(string)
	if code, _, _ := pharmacy.call("POST", "/api/trusted", map[string]any{"label": "Dr Test", "card": card, "howChecked": "in person"}); code == 200 {
		t.Fatal("registered without comparing the fingerprint")
	}
	pharmacy.must("POST", "/api/trusted", map[string]any{"label": "Dr Test", "card": card, "howChecked": "in person", "compared": true})

	scan = pharmacy.must("POST", "/api/scan", map[string]string{"text": is.Text + "\n"})
	if scan["status"] != string(rx.StatusVerified) {
		t.Fatalf("verified: %v", scan)
	}
	pharmacy.clock = time.Date(2026, 12, 3, 9, 0, 0, 0, time.FixedZone("PHT", 8*3600))
	pharmacy.must("POST", "/api/dispense", map[string]any{"rxId": antiID, "line": 0, "qty": "14", "pharmacist": "Pharm One"})
	code, out, _ := pharmacy.call("POST", "/api/dispense", map[string]any{"rxId": antiID, "line": 0, "qty": "8", "pharmacist": "Pharm One"})
	if code == 200 || !strings.Contains(out["error"].(string), "only 7") {
		t.Fatalf("over-dispense: %d %v", code, out)
	}
	if code, _, _ := pharmacy.call("POST", "/api/dispense", map[string]any{"rxId": antiID, "line": 0, "qty": "1,5", "pharmacist": "Pharm One"}); code == 200 {
		t.Fatal("a decimal-comma quantity was accepted")
	}

	// Expiry is judged on the day of dispensing.
	pharmacy.clock = time.Date(2026, 12, 8, 9, 0, 0, 0, time.FixedZone("PHT", 8*3600))
	code, out, _ = pharmacy.call("POST", "/api/dispense", map[string]any{"rxId": antiID, "line": 0, "qty": "7", "pharmacist": "Pharm One"})
	if code == 200 || !strings.Contains(out["error"].(string), "expired") {
		t.Fatalf("dispensed after expiry: %d %v", code, out)
	}

	// The register survives a restart and voids are entries.
	pharmacy.must("POST", "/api/void", map[string]any{"seq": 1, "pharmacist": "Pharm One", "reason": "recorded on the wrong prescription"})
	again := newInstall(t, filepath.Dir(pharmacy.store.Path()))
	st := again.must("GET", "/api/state", nil)
	if events := st["events"].([]any); len(events) != 2 {
		t.Fatalf("after restart: %v", events)
	}
	_, _, csv := again.call("GET", "/api/dispensing.csv", nil)
	if !bytes.Contains(csv, []byte(",void,1,")) || !bytes.Contains(csv, []byte("Amoxicillin")) {
		t.Fatalf("csv: %s", csv)
	}

	// Retiring the key stops it verifying.
	fp := st["trusted"].([]any)[0].(map[string]any)["fingerprint"].(string)
	again.must("POST", "/api/trusted/retire", map[string]string{"fingerprint": fp})
	if s := again.must("POST", "/api/scan", map[string]string{"text": is.Text}); s["status"] != string(rx.StatusRetiredSigner) {
		t.Fatalf("retired: %v", s)
	}
}

func TestCorrectionSupersedesAtThePharmacy(t *testing.T) {
	clinic := newInstall(t, t.TempDir())
	pharmacy := newInstall(t, t.TempDir())
	setUpClinic(t, clinic)
	first := clinic.must("POST", "/api/issue", order(paraIn()))["ids"].([]any)[0].(string)
	fixed := order(paraIn())
	fixed["order"] = rx.Order{Patient: rx.Patient{Name: "Patient A"}, Lines: []rx.LineInput{paraIn()}, Supersedes: first}
	second := clinic.must("POST", "/api/issue", fixed)["ids"].([]any)[0].(string)

	card := clinic.must("GET", "/api/state", nil)["keyCard"].(string)
	pharmacy.must("POST", "/api/trusted", map[string]any{"label": "Dr Test", "card": card, "howChecked": "phone call", "compared": true})
	a, _ := clinic.srv.issued(first)
	b, _ := clinic.srv.issued(second)
	pharmacy.must("POST", "/api/scan", map[string]string{"text": b.Text})
	scan := pharmacy.must("POST", "/api/scan", map[string]string{"text": a.Text})
	blocks := scan["assessment"].(map[string]any)["blocks"].([]any)
	if len(blocks) != 1 || !strings.Contains(blocks[0].(string), second) {
		t.Fatalf("the replaced prescription is not blocked: %v", blocks)
	}
	if code, _, _ := pharmacy.call("POST", "/api/dispense", map[string]any{"rxId": first, "line": 0, "qty": "1", "pharmacist": "P"}); code == 200 {
		t.Fatal("dispensed from a replaced prescription")
	}
	// Correcting a prescription this install never issued is refused.
	bad := order(paraIn())
	bad["order"] = rx.Order{Patient: rx.Patient{Name: "Patient A"}, Lines: []rx.LineInput{paraIn()}, Supersedes: "RX-NOT-HERE"}
	if code, _, _ := clinic.call("POST", "/api/issue", bad); code == 200 {
		t.Fatal("superseded an unknown prescription")
	}
}

func TestPDFRefusesWhatItCannotSpell(t *testing.T) {
	in := newInstall(t, t.TempDir())
	setUpClinic(t, in)
	body := order(paraIn())
	body["order"] = rx.Order{Patient: rx.Patient{Name: "रमेश कुमार"}, Lines: []rx.LineInput{paraIn()}}
	id := in.must("POST", "/api/issue", body)["ids"].([]any)[0].(string)
	code, out, _ := in.call("GET", "/api/rx/"+id+"/pdf", nil)
	if code == 200 || !strings.Contains(out["error"].(string), "Print") {
		t.Fatalf("pdf: %d %v", code, out)
	}
	_, _, page := in.call("GET", "/print/"+id, nil)
	if !bytes.Contains(page, []byte("रमेश कुमार")) {
		t.Fatal("the print page lost the name")
	}
	// And a Latin-1 name prints as itself.
	body["order"] = rx.Order{Patient: rx.Patient{Name: "Niño Peña"}, Lines: []rx.LineInput{paraIn()}}
	id = in.must("POST", "/api/issue", body)["ids"].([]any)[0].(string)
	if code, _, _ := in.call("GET", "/api/rx/"+id+"/pdf", nil); code != 200 {
		t.Fatal("a Latin-1 name was refused")
	}
}

func TestTheSameNumberWithDifferentTextIsAConflict(t *testing.T) {
	clinic := newInstall(t, t.TempDir())
	pharmacy := newInstall(t, t.TempDir())
	setUpClinic(t, clinic)
	id := clinic.must("POST", "/api/issue", order(paraIn()))["ids"].([]any)[0].(string)
	is, _ := clinic.srv.issued(id)
	priv, _ := clinic.store.EnsureKey()
	twin := is.Rx
	twin.Lines[0].Qty = 30
	text, _ := rx.Sign(twin, priv)
	card := clinic.must("GET", "/api/state", nil)["keyCard"].(string)
	pharmacy.must("POST", "/api/trusted", map[string]any{"label": "Dr Test", "card": card, "howChecked": "x", "compared": true})
	pharmacy.must("POST", "/api/scan", map[string]string{"text": is.Text})
	if code, _, _ := pharmacy.call("POST", "/api/scan", map[string]string{"text": text}); code != http.StatusConflict {
		t.Fatalf("a second text under the same number: %d", code)
	}
}

func TestUnreadableScanIsLoud(t *testing.T) {
	in := newInstall(t, t.TempDir())
	out := in.must("POST", "/api/scan", map[string]string{"text": "OMRX1.abc"})
	if out["status"] != string(rx.StatusUnreadable) || !strings.HasPrefix(out["message"].(string), "COULD NOT READ") {
		t.Fatalf("%v", out)
	}
}

// Trap 23: a damaged file never opens as an empty register, and neither does
// a damaged key.
func TestDamagedFilesAreRefused(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "data.json")
	// "null" decodes without error into nothing: it must not open as an empty register
	for _, content := range []string{"", "{\"issued\": [", "not json", "null", " null\n"} {
		_ = os.WriteFile(path, []byte(content), 0o600)
		if _, err := OpenStore(path); err == nil {
			t.Fatalf("opened %q", content)
		}
	}
	_ = os.Remove(path)
	_ = os.WriteFile(path+".signing-key", []byte("short\n"), 0o600)
	if _, err := OpenStore(path); err == nil || !strings.Contains(err.Error(), "signing key") {
		t.Fatalf("damaged key: %v", err)
	}
}

func TestAFailedSaveLeavesMemoryUnchanged(t *testing.T) {
	dir := t.TempDir()
	in := newInstall(t, dir)
	setUpClinic(t, in)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o700)
	code, _, _ := in.call("PUT", "/api/settings", map[string]any{"market": "PH", "doctor": map[string]string{"n": "Changed", "r": "1"}})
	if code == 200 {
		t.Skip("this file system let a read-only directory be written")
	}
	if st := in.must("GET", "/api/state", nil); st["doctor"].(map[string]any)["n"] != "Dr Test Example" {
		t.Fatal("memory changed although the save failed")
	}
}

func TestUnknownFieldsAndMarketsAreRefused(t *testing.T) {
	in := newInstall(t, t.TempDir())
	if code, _, _ := in.call("PUT", "/api/settings", map[string]any{"market": "US", "doctor": map[string]string{}}); code == 200 {
		t.Fatal("unknown market accepted")
	}
	if code, _, _ := in.call("POST", "/api/scan", map[string]any{"text": "x", "trust": true}); code == 200 {
		t.Fatal("unknown field accepted")
	}
}

// A prescription too big for one QR is refused at issue, never issued with a
// code nobody can scan.
func TestAnOrderTooLargeForOneQRIsRefused(t *testing.T) {
	in := newInstall(t, t.TempDir())
	setUpClinic(t, in)
	long := strings.Repeat("x", 79)
	var lines []rx.LineInput
	for i := 0; i < rx.MaxLines; i++ {
		l := paraIn()
		l.Generic = long[:70] + string(rune('a'+i))
		l.Brand, l.Route, l.Note, l.Form = long, long, long, long
		lines = append(lines, l)
	}
	body := order(lines...)
	body["confirmWarnings"] = true
	code, out, _ := in.call("POST", "/api/issue", body)
	if code == 200 || !strings.Contains(out["error"].(string), "too long for one QR") {
		t.Fatalf("%d %v", code, out)
	}
	if st := in.must("GET", "/api/state", nil); len(st["issued"].([]any)) != 0 {
		t.Fatal("part of a refused order was kept")
	}
}

// Any page open in the pharmacist's browser can send requests to a loopback
// port. One that registered a forger's key card would make the forger's
// prescriptions read as "Signature verified".
func TestAnotherWebsiteCannotDriveTheAPI(t *testing.T) {
	in := newInstall(t, t.TempDir())
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	body := `{"label":"Dr Real Doctor","card":"` + rx.KeyCard(pub) + `","howChecked":"in person","compared":true}`
	send := func(method, path, host, origin, body string) int {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host = host
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		rec := httptest.NewRecorder()
		in.srv.ServeHTTP(rec, req)
		return rec.Code
	}
	// a blind cross-origin POST, as fetch(..., {mode: "no-cors"}) from another site sends it
	if code := send("POST", "/api/trusted", "127.0.0.1:20254", "http://127.0.0.1:25254", body); code != http.StatusForbidden {
		t.Fatalf("a key card posted by another website: %d, want 403", code)
	}
	if code := send("POST", "/api/trusted", "127.0.0.1:20254", "null", body); code != http.StatusForbidden {
		t.Fatalf("a key card posted from a sandboxed page: %d, want 403", code)
	}
	// DNS rebinding: a website's own name pointed at 127.0.0.1, so the browser treats it as same-origin
	if code := send("GET", "/api/state", "attacker.example:20254", "", ""); code != http.StatusForbidden {
		t.Fatalf("a request addressed to another site's name: %d, want 403", code)
	}
	if code := send("POST", "/api/trusted", "attacker.example:20254", "http://attacker.example:20254", body); code != http.StatusForbidden {
		t.Fatalf("a rebinding write: %d, want 403", code)
	}
	var trusted int
	in.store.Read(func(d *Data) { trusted = len(d.Trusted) })
	if trusted != 0 {
		t.Fatalf("%d key(s) registered by another website", trusted)
	}
	// the tool's own page, at either loopback name, still works
	if code := send("POST", "/api/trusted", "localhost:20254", "http://localhost:20254", body); code != http.StatusOK {
		t.Fatalf("the tool's own page: %d, want 200", code)
	}
	if code := send("GET", "/api/state", "[::1]:20254", "", ""); code != http.StatusOK {
		t.Fatalf("IPv6 loopback: %d, want 200", code)
	}
}
