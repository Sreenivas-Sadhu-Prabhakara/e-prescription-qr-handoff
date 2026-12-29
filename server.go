package main

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/e-prescription-qr-handoff/internal/qr"
	"github.com/sreenivas-sadhu-prabhakara/e-prescription-qr-handoff/internal/rx"
)

const maxBodyBytes = 1 << 20

// Server wires the local interface and the JSON API over one Store. It is
// same-origin and makes no outbound request of any kind.
type Server struct {
	store *Store
	ui    fs.FS
	mux   *http.ServeMux
	now   func() time.Time
}

// NewServer builds the router.
func NewServer(store *Store, ui fs.FS) *Server {
	s := &Server{store: store, ui: ui, mux: http.NewServeMux(), now: time.Now}
	s.routes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	if err := sameOrigin(r); err != nil {
		writeError(w, http.StatusForbidden, err)
		return
	}
	s.mux.ServeHTTP(w, r)
}

// sameOrigin keeps other websites out. Any page open in the same browser can
// send requests to a loopback port, and one that registered a forger's key card
// would make forged prescriptions read as verified. A Host that is a name other
// than localhost is DNS rebinding (a website's name pointed at this machine); a
// write whose Origin is not this address was sent by another page.
func sameOrigin(r *http.Request) error {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if host != "localhost" && net.ParseIP(strings.Trim(host, "[]")) == nil {
		return fmt.Errorf("this tool answers only at its own address (127.0.0.1 or localhost), not at %q", r.Host)
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		if o := r.Header.Get("Origin"); o != "" && o != "http://"+r.Host {
			return fmt.Errorf("refused: this request was sent by another website (%s), not by this tool's own page", o)
		}
	}
	return nil
}

func (s *Server) routes() {
	s.mux.Handle("GET /", http.FileServerFS(s.ui))
	s.mux.HandleFunc("GET /api/state", s.handleState)
	s.mux.HandleFunc("PUT /api/settings", s.handleSettings)
	s.mux.HandleFunc("PUT /api/validity", s.handleValidity)
	s.mux.HandleFunc("POST /api/validity/confirm", s.handleConfirmValidity)
	s.mux.HandleFunc("POST /api/preview", s.handlePreview)
	s.mux.HandleFunc("POST /api/issue", s.handleIssue)
	s.mux.HandleFunc("GET /api/rx/{id}", s.handleGetRx)
	s.mux.HandleFunc("GET /api/rx/{id}/qr.svg", s.handleQR)
	s.mux.HandleFunc("GET /api/rx/{id}/pdf", s.handlePDF)
	s.mux.HandleFunc("GET /print/{id}", s.handlePrint)
	s.mux.HandleFunc("POST /api/keycard", s.handleMakeKey)
	s.mux.HandleFunc("GET /api/keycard.svg", s.handleKeyQR)
	s.mux.HandleFunc("POST /api/keycard/inspect", s.handleInspectCard)
	s.mux.HandleFunc("POST /api/trusted", s.handleTrust)
	s.mux.HandleFunc("POST /api/trusted/retire", s.handleRetire)
	s.mux.HandleFunc("POST /api/scan", s.handleScan)
	s.mux.HandleFunc("POST /api/dispense", s.handleDispense)
	s.mux.HandleFunc("POST /api/void", s.handleVoid)
	s.mux.HandleFunc("GET /api/dispensing.csv", s.handleCSV)
}

func (s *Server) today() string { return s.now().Format(rx.DateLayout) }

func newID(prefix string, now time.Time) string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return prefix + now.Format("20060102") + "-" + strings.ToUpper(hex.EncodeToString(b))
}

// ---------- state ----------

type issuedSummary struct {
	ID           string   `json:"id"`
	Order        string   `json:"order"`
	Part         int      `json:"part"`
	Parts        int      `json:"parts"`
	Kind         rx.Kind  `json:"kind"`
	Issued       string   `json:"issued"`
	LastValidDay string   `json:"lastValidDay"`
	Patient      string   `json:"patient"`
	Medicines    []string `json:"medicines"`
	Supersedes   string   `json:"supersedes"`
	SupersededBy []string `json:"supersededBy"`
	KeyID        string   `json:"keyId"`
}

type stateResponse struct {
	Today         string              `json:"today"`
	DataFile      string              `json:"dataFile"`
	KeyFile       string              `json:"keyFile"`
	Market        rx.Market           `json:"market"`
	Doctor        rx.Doctor           `json:"doctor"`
	Validity      rx.Validity         `json:"validity"`
	DefaultValid  rx.Validity         `json:"defaultValidity"`
	ValidityReady string              `json:"validityReady"`
	StrengthUnits []string            `json:"strengthUnits"`
	MaxLines      int                 `json:"maxLines"`
	Fingerprint   string              `json:"fingerprint"`
	KeyCard       string              `json:"keyCard"`
	OldKeyIssued  int                 `json:"oldKeyIssued"`
	Issued        []issuedSummary     `json:"issued"`
	Trusted       []rx.TrustedKey     `json:"trusted"`
	Events        []rx.Event          `json:"events"`
	Voided        map[int]bool        `json:"voided"`
	Scanned       int                 `json:"scanned"`
	DoctorGaps    []rx.Problem        `json:"doctorGaps"`
	Markets       []map[string]string `json:"markets"`
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	out := stateResponse{
		Today: s.today(), DataFile: s.store.Path(), KeyFile: s.store.KeyPath(),
		StrengthUnits: rx.StrengthUnits, MaxLines: rx.MaxLines,
		Issued: []issuedSummary{}, Trusted: []rx.TrustedKey{}, Events: []rx.Event{}, DoctorGaps: []rx.Problem{},
		Markets: []map[string]string{{"code": "PH", "label": "Philippines"}, {"code": "IN", "label": "India"}},
	}
	if pub := s.store.Public(); pub != nil {
		out.Fingerprint = rx.Fingerprint(pub)
		out.KeyCard = rx.KeyCard(pub)
	}
	s.store.Read(func(d *Data) {
		out.Market, out.Doctor = d.Market, d.Doctor
		out.Validity, out.DefaultValid = d.Validity[d.Market], rx.DefaultValidity(d.Market)
		if err := out.Validity.Ready(); err != nil {
			out.ValidityReady = err.Error()
		}
		out.DoctorGaps = append(out.DoctorGaps, rx.DoctorProblems(d.Doctor)...)
		superseded := map[string][]string{}
		for _, is := range d.Issued {
			if is.Rx.Supersedes != "" {
				superseded[is.Rx.Supersedes] = append(superseded[is.Rx.Supersedes], is.ID)
			}
		}
		for i := len(d.Issued) - 1; i >= 0; i-- {
			is := d.Issued[i]
			sum := issuedSummary{ID: is.ID, Order: is.Rx.Order, Part: is.Rx.Part, Parts: is.Rx.Parts, Kind: is.Rx.Kind,
				Issued: is.Rx.Issued, LastValidDay: is.Rx.LastValidDay, Patient: is.Rx.Patient.Name,
				Supersedes: is.Rx.Supersedes, SupersededBy: superseded[is.ID], KeyID: is.Rx.KeyID}
			if sum.SupersededBy == nil {
				sum.SupersededBy = []string{}
			}
			for _, l := range is.Rx.Lines {
				sum.Medicines = append(sum.Medicines, l.Generic+" "+l.StrengthText())
			}
			if out.Fingerprint != "" && is.Rx.KeyID != out.Fingerprint {
				out.OldKeyIssued++
			}
			out.Issued = append(out.Issued, sum)
		}
		out.Trusted = append(out.Trusted, d.Trusted...)
		out.Events = append(out.Events, d.Events...)
		out.Voided = rx.Voided(d.Events)
		out.Scanned = len(d.Scanned)
	})
	writeJSON(w, http.StatusOK, out)
}

// ---------- doctor's settings ----------

type settingsRequest struct {
	Market rx.Market `json:"market"`
	Doctor rx.Doctor `json:"doctor"`
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	var req settingsRequest
	if err := decodeBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if !req.Market.Valid() {
		writeError(w, http.StatusBadRequest, fmt.Errorf("market %q is not IN or PH", req.Market))
		return
	}
	d := req.Doctor
	for _, f := range []*string{&d.Name, &d.Qualification, &d.RegNo, &d.Council, &d.PTR, &d.Clinic, &d.Address, &d.Phone} {
		*f = strings.Join(strings.Fields(*f), " ")
	}
	for _, p := range rx.DoctorProblems(d) {
		if p.Field == "doctor" {
			writeError(w, http.StatusBadRequest, errors.New(p.Message))
			return
		}
	}
	err := s.store.Write(func(data *Data) error {
		data.Market, data.Doctor = req.Market, d
		return nil
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.handleState(w, r)
}

type validityRequest struct {
	AntimicrobialDays string `json:"antimicrobialDays"`
	OtherDays         string `json:"otherDays"`
}

func (s *Server) handleValidity(w http.ResponseWriter, r *http.Request) {
	var req validityRequest
	if err := decodeBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	anti, err := rx.ParseCount(req.AntimicrobialDays, 366)
	if err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("antibiotic validity: %w", err))
		return
	}
	other, err := rx.ParseCount(req.OtherDays, 366)
	if err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("other medicines validity: %w", err))
		return
	}
	if anti < 1 || other < 1 {
		writeError(w, http.StatusBadRequest, errors.New("each validity must be at least 1 day"))
		return
	}
	err = s.store.Write(func(d *Data) error {
		v := d.Validity[d.Market]
		if v.AntimicrobialDays == anti && v.OtherDays == other {
			return nil
		}
		def := rx.DefaultValidity(d.Market)
		if def.Sourced && def.AntimicrobialDays == anti && def.OtherDays == other {
			v = def
		} else {
			v = rx.Validity{AntimicrobialDays: anti, OtherDays: other,
				Basis: "The clinic's own figures (" + d.Market.Label() + "), not a published rule: unverified"}
		}
		v.ConfirmedAt = "" // a changed figure must be confirmed again
		d.Validity[d.Market] = v
		return nil
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.handleState(w, r)
}

func (s *Server) handleConfirmValidity(w http.ResponseWriter, r *http.Request) {
	err := s.store.Write(func(d *Data) error {
		v := d.Validity[d.Market]
		if v.AntimicrobialDays < 1 || v.OtherDays < 1 {
			return errors.New("set both validity figures before confirming them")
		}
		v.ConfirmedAt = s.now().Format(time.RFC3339)
		d.Validity[d.Market] = v
		return nil
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.handleState(w, r)
}

// ---------- issuing ----------

type planPart struct {
	Kind         rx.Kind  `json:"kind"`
	ValidDays    int      `json:"validDays"`
	LastValidDay string   `json:"lastValidDay"`
	Medicines    []string `json:"medicines"`
}

type previewResponse struct {
	Problems []rx.Problem `json:"problems"`
	Warnings []rx.Warning `json:"warnings"`
	Blocking []string     `json:"blocking"`
	Plan     []planPart   `json:"plan"`
}

// preview checks an order without issuing it.
func (s *Server) preview(o rx.Order) (previewResponse, rx.Patient, []rx.Line) {
	out := previewResponse{Problems: []rx.Problem{}, Warnings: []rx.Warning{}, Blocking: []string{}, Plan: []planPart{}}
	p, lines, problems := rx.ParseOrder(o)
	out.Problems = append(out.Problems, problems...)
	now := s.now()
	s.store.Read(func(d *Data) {
		for _, dp := range rx.DoctorProblems(d.Doctor) {
			out.Blocking = append(out.Blocking, dp.Message)
		}
		v := d.Validity[d.Market]
		if err := v.Ready(); err != nil {
			out.Blocking = append(out.Blocking, err.Error())
		}
		if sup := strings.TrimSpace(o.Supersedes); sup != "" {
			found := false
			for _, is := range d.Issued {
				found = found || is.ID == sup
			}
			if !found {
				out.Blocking = append(out.Blocking, "the prescription being corrected, "+sup+", was not issued from this install")
			}
		}
		if len(problems) == 0 {
			out.Warnings = append(out.Warnings, rx.Warnings(lines)...)
			for _, part := range rx.Plan(lines) {
				k := rx.KindGeneral
				if part[0].Class == rx.ClassAntimicrobial {
					k = rx.KindAntimicrobial
				}
				pp := planPart{Kind: k, ValidDays: v.Days(k)}
				if pp.ValidDays > 0 {
					pp.LastValidDay = rx.LastValidDay(now, pp.ValidDays)
				}
				for _, l := range part {
					pp.Medicines = append(pp.Medicines, l.Generic+" "+l.StrengthText())
				}
				out.Plan = append(out.Plan, pp)
			}
		}
	})
	return out, p, lines
}

func (s *Server) handlePreview(w http.ResponseWriter, r *http.Request) {
	var o rx.Order
	if err := decodeBody(r, &o); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	out, _, _ := s.preview(o)
	writeJSON(w, http.StatusOK, out)
}

type issueRequest struct {
	Order           rx.Order `json:"order"`
	ConfirmWarnings bool     `json:"confirmWarnings"`
}

func (s *Server) handleIssue(w http.ResponseWriter, r *http.Request) {
	var req issueRequest
	if err := decodeBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	check, patient, lines := s.preview(req.Order)
	if len(check.Problems) > 0 || len(check.Blocking) > 0 {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "the prescription was not issued: fix the items listed", "preview": check})
		return
	}
	if len(check.Warnings) > 0 && !req.ConfirmWarnings {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "confirm the warnings before issuing", "preview": check})
		return
	}
	priv, err := s.store.EnsureKey()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	kid := rx.Fingerprint(s.store.Public())
	now := s.now()
	var ids []string
	err = s.store.Write(func(d *Data) error {
		order := newID("ORD-", now)
		built := rx.Build(d.Market, d.Validity[d.Market], d.Doctor, patient, lines, req.Order.Supersedes, order, kid, now,
			func() string { return newID("RX-", now) })
		for _, p := range built {
			text, err := rx.Sign(p, priv)
			if err != nil {
				return err
			}
			if _, err := qr.Encode(text); err != nil {
				return fmt.Errorf("prescription %d of %d is too long for one QR code: shorten the notes or split the order", p.Part, p.Parts)
			}
			d.Issued = append(d.Issued, Issued{ID: p.ID, Text: text, Rx: p})
			ids = append(ids, p.ID)
		}
		return nil
	})
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ids": ids})
}

func (s *Server) issued(id string) (Issued, bool) {
	var out Issued
	found := false
	s.store.Read(func(d *Data) {
		for _, is := range d.Issued {
			if is.ID == id {
				out, found = is, true
			}
		}
	})
	return out, found
}

func (s *Server) handleGetRx(w http.ResponseWriter, r *http.Request) {
	is, ok := s.issued(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, errors.New("no prescription with that number was issued here"))
		return
	}
	inputs := []rx.LineInput{}
	for _, l := range is.Rx.Lines {
		inputs = append(inputs, l.Input())
	}
	writeJSON(w, http.StatusOK, map[string]any{"rx": is.Rx, "text": is.Text, "inputs": inputs, "lines": describe(is.Rx)})
}

func describe(p rx.Prescription) []rx.LineState {
	return rx.Assess(p, "", nil, nil).Lines
}

func writeSVG(w http.ResponseWriter, text string) {
	code, err := qr.Encode(text)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err)
		return
	}
	w.Header().Set("Content-Type", "image/svg+xml")
	_, _ = io.WriteString(w, code.SVG())
}

func (s *Server) handleQR(w http.ResponseWriter, r *http.Request) {
	is, ok := s.issued(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, errors.New("no prescription with that number was issued here"))
		return
	}
	writeSVG(w, is.Text)
}

func (s *Server) handlePDF(w http.ResponseWriter, r *http.Request) {
	is, ok := s.issued(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, errors.New("no prescription with that number was issued here"))
		return
	}
	raw, err := prescriptionPDF(is)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err)
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	// The file name carries the prescription number only, never the patient's name.
	w.Header().Set("Content-Disposition", `attachment; filename="`+is.ID+`.pdf"`)
	_, _ = w.Write(raw)
}

// ---------- keys ----------

func (s *Server) handleMakeKey(w http.ResponseWriter, r *http.Request) {
	if _, err := s.store.EnsureKey(); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.handleState(w, r)
}

func (s *Server) handleKeyQR(w http.ResponseWriter, r *http.Request) {
	pub := s.store.Public()
	if pub == nil {
		writeError(w, http.StatusNotFound, errors.New("no signing key has been made yet"))
		return
	}
	writeSVG(w, rx.KeyCard(pub))
}

// handleInspectCard shows a key card's fingerprint before it is registered,
// so the pharmacist can compare it with the doctor's own copy first.
func (s *Server) handleInspectCard(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Card string `json:"card"`
	}
	if err := decodeBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	pub, err := rx.ParseKeyCard(req.Card)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"fingerprint": rx.Fingerprint(pub)})
}

type trustRequest struct {
	Label      string `json:"label"`
	Card       string `json:"card"`
	HowChecked string `json:"howChecked"`
	Compared   bool   `json:"compared"`
}

func (s *Server) handleTrust(w http.ResponseWriter, r *http.Request) {
	var req trustRequest
	if err := decodeBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	pub, err := rx.ParseKeyCard(req.Card)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	label := strings.Join(strings.Fields(req.Label), " ")
	how := strings.Join(strings.Fields(req.HowChecked), " ")
	if label == "" || how == "" {
		writeError(w, http.StatusBadRequest, errors.New("type the doctor's name and how you confirmed the key belongs to them"))
		return
	}
	if !req.Compared {
		writeError(w, http.StatusBadRequest, fmt.Errorf("compare the fingerprint %s with the doctor's own copy, then tick the box", rx.Fingerprint(pub)))
		return
	}
	fp := rx.Fingerprint(pub)
	err = s.store.Write(func(d *Data) error {
		for _, k := range d.Trusted {
			if k.Fingerprint == fp {
				return fmt.Errorf("this key (%s) is already registered as %s", fp, k.Label)
			}
		}
		d.Trusted = append(d.Trusted, rx.TrustedKey{Fingerprint: fp, PublicKey: base64.StdEncoding.EncodeToString(pub),
			Label: label, HowChecked: how, AddedAt: s.now().Format(time.RFC3339)})
		return nil
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.handleState(w, r)
}

func (s *Server) handleRetire(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Fingerprint string `json:"fingerprint"`
	}
	if err := decodeBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	err := s.store.Write(func(d *Data) error {
		for i := range d.Trusted {
			if d.Trusted[i].Fingerprint == req.Fingerprint {
				if d.Trusted[i].RetiredAt != "" {
					return errors.New("that key is already retired")
				}
				d.Trusted[i].RetiredAt = s.now().Format(time.RFC3339)
				return nil
			}
		}
		return errors.New("no registered key has that fingerprint")
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.handleState(w, r)
}

// ---------- the pharmacy counter ----------

type scanResponse struct {
	Status        rx.Status        `json:"status"`
	Message       string           `json:"message"`
	ClaimedDoctor *rx.Doctor       `json:"claimedDoctor,omitempty"`
	KeyID         string           `json:"keyId,omitempty"`
	Signer        *rx.TrustedKey   `json:"signer,omitempty"`
	Rx            *rx.Prescription `json:"rx,omitempty"`
	Assessment    *rx.Assessment   `json:"assessment,omitempty"`
	FirstSeen     string           `json:"firstSeen,omitempty"`
}

var statusMessages = map[rx.Status]string{
	rx.StatusUnknownSigner: "NOT VERIFIED. This code was signed by a key this pharmacy has not registered. It may be genuine, or anyone may have made it. Do not dispense from it: register the doctor's key card first (Settings), after checking it with the doctor.",
	rx.StatusRetiredSigner: "NOT ACCEPTED. The signing key was retired at this pharmacy. Ask the doctor for their current key card.",
	rx.StatusAltered:       "ALTERED OR DAMAGED. The signature does not match the text. Either it was changed after the doctor signed it or it was damaged in scanning. Scan it again; if it still fails, do not dispense.",
}

// verifyStored re-checks a stored prescription against today's keys. The
// browser never supplies the prescription for a dispense; the signed original
// does.
func verifyStored(d *Data, id string) (rx.Prescription, Scanned, error) {
	for _, sc := range d.Scanned {
		if sc.ID != id {
			continue
		}
		dec, err := rx.Decode(sc.Text)
		if err != nil {
			return rx.Prescription{}, sc, err
		}
		if st, _ := rx.Verify(dec, d.Trusted); st != rx.StatusVerified {
			return rx.Prescription{}, sc, errors.New(statusMessages[st])
		}
		return dec.Rx, sc, nil
	}
	return rx.Prescription{}, Scanned{}, errors.New("scan the prescription first")
}

func known(d *Data) []rx.Prescription {
	var out []rx.Prescription
	for _, sc := range d.Scanned {
		if dec, err := rx.Decode(sc.Text); err == nil {
			if st, _ := rx.Verify(dec, d.Trusted); st == rx.StatusVerified {
				out = append(out, dec.Rx)
			}
		}
	}
	return out
}

func (s *Server) handleScan(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Text string `json:"text"`
	}
	if err := decodeBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	dec, err := rx.Decode(req.Text)
	if err != nil {
		writeJSON(w, http.StatusOK, scanResponse{Status: rx.StatusUnreadable, Message: "COULD NOT READ. " + err.Error()})
		return
	}
	var status rx.Status
	var signer *rx.TrustedKey
	s.store.Read(func(d *Data) { status, signer = rx.Verify(dec, d.Trusted) })
	if status != rx.StatusVerified {
		doc := dec.Rx.Doctor
		writeJSON(w, http.StatusOK, scanResponse{Status: status, Message: statusMessages[status], ClaimedDoctor: &doc, KeyID: dec.Rx.KeyID})
		return
	}
	text := strings.TrimSpace(req.Text)
	now := s.now()
	var out scanResponse
	err = s.store.Write(func(d *Data) error {
		first := now.Format(time.RFC3339)
		found := false
		for _, sc := range d.Scanned {
			if sc.ID == dec.Rx.ID {
				if sc.Text != text {
					return fmt.Errorf("CONFLICT. A different prescription with the same number %s was scanned here on %s. Do not dispense; contact the doctor", sc.ID, sc.FirstSeen)
				}
				first, found = sc.FirstSeen, true
			}
		}
		if !found {
			d.Scanned = append(d.Scanned, Scanned{ID: dec.Rx.ID, Text: text, FirstSeen: first})
		}
		a := rx.Assess(dec.Rx, now.Format(rx.DateLayout), known(d), d.Events)
		p := dec.Rx
		signerCopy := *signer
		out = scanResponse{Status: rx.StatusVerified, Rx: &p, Assessment: &a, Signer: &signerCopy, FirstSeen: first,
			Message: "Signature verified against the key you registered for " + signer.Label + "."}
		return nil
	})
	if err != nil {
		writeError(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

type dispenseRequest struct {
	RxID       string `json:"rxId"`
	Line       int    `json:"line"`
	Qty        string `json:"qty"`
	Pharmacist string `json:"pharmacist"`
	Note       string `json:"note"`
}

func (s *Server) handleDispense(w http.ResponseWriter, r *http.Request) {
	var req dispenseRequest
	if err := decodeBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	qty, err := rx.ParseCount(req.Qty, 100000)
	if err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("quantity: %w", err))
		return
	}
	now := s.now()
	var a rx.Assessment
	err = s.store.Write(func(d *Data) error {
		p, _, err := verifyStored(d, req.RxID)
		if err != nil {
			return err
		}
		e, err := rx.Dispense(p, rx.Assess(p, now.Format(rx.DateLayout), known(d), d.Events), req.Line, qty, req.Pharmacist, req.Note)
		if err != nil {
			return err
		}
		e.Seq, e.RecordedAt = len(d.Events)+1, now.Format(time.RFC3339)
		d.Events = append(d.Events, e)
		a = rx.Assess(p, now.Format(rx.DateLayout), known(d), d.Events)
		return nil
	})
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"assessment": a})
}

type voidRequest struct {
	Seq        int    `json:"seq"`
	Pharmacist string `json:"pharmacist"`
	Reason     string `json:"reason"`
}

func (s *Server) handleVoid(w http.ResponseWriter, r *http.Request) {
	var req voidRequest
	if err := decodeBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	now := s.now()
	err := s.store.Write(func(d *Data) error {
		e, err := rx.Void(d.Events, req.Seq, req.Pharmacist, req.Reason)
		if err != nil {
			return err
		}
		e.Seq, e.RecordedAt = len(d.Events)+1, now.Format(time.RFC3339)
		d.Events = append(d.Events, e)
		return nil
	})
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err)
		return
	}
	s.handleState(w, r)
}

// csvCell stops a spreadsheet from running a typed name as a formula.
func csvCell(v string) string {
	if v != "" && strings.ContainsAny(v[:1], "=+-@\t\r") {
		return "'" + v
	}
	return v
}

func (s *Server) handleCSV(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="dispensing-register.csv"`)
	out := csv.NewWriter(w)
	_ = out.Write([]string{"entry", "kind", "voids_entry", "recorded_at", "prescription", "line", "patient", "medicine", "strength",
		"qty", "unit", "prescribed", "last_valid_day", "doctor", "doctor_key", "pharmacist", "note_or_reason", "voided_later"})
	s.store.Read(func(d *Data) {
		voided := rx.Voided(d.Events)
		for _, e := range d.Events {
			voids := ""
			if e.Kind == rx.EventVoid {
				voids = strconv.Itoa(e.Voids)
			}
			_ = out.Write([]string{strconv.Itoa(e.Seq), string(e.Kind), voids, e.RecordedAt, e.RxID, strconv.Itoa(e.Line + 1),
				csvCell(e.Patient), csvCell(e.Generic), e.Strength, strconv.Itoa(e.Qty), csvCell(e.QtyUnit), strconv.Itoa(e.Prescribed),
				e.LastValidDay, csvCell(e.Doctor), e.KeyID, csvCell(e.Pharmacist), csvCell(e.Note), strconv.FormatBool(voided[e.Seq])})
		}
	})
	out.Flush()
}

// ---------- plumbing ----------

func decodeBody(r *http.Request, target any) error {
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("could not read the request: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(true)
	_ = encoder.Encode(payload)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
