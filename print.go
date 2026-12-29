package main

import (
	"errors"
	"html/template"
	"net/http"
)

// The print page is the browser's own rendering of the prescription, so it
// prints every script the patient's or medicine's name is written in, which the
// PDF's built-in fonts cannot.
var printPage = template.Must(template.New("print").Funcs(template.FuncMap{
	"inc":    func(i int) int { return i + 1 },
	"banner": banner,
	"issued": issuedAt,
}).Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="default-src 'self'; base-uri 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; font-src 'self'; form-action 'self'; connect-src 'self'">
<meta name="robots" content="noindex, nofollow">
<title>Prescription {{.Rx.ID}} · Open MSME</title>
<link rel="icon" href="/assets/favicon.svg" type="image/svg+xml">
<link rel="stylesheet" href="/assets/style.css">
<link rel="stylesheet" href="/assets/accent.css">
<link rel="stylesheet" href="/assets/print.css">
</head>
<body class="rxpage">
<main class="sheet">
  <header class="rxhead">
    <div>
      <p class="clinic">{{if .Rx.Doctor.Clinic}}{{.Rx.Doctor.Clinic}}{{else}}{{.Rx.Doctor.Name}}{{end}}</p>
      {{if .Rx.Doctor.Address}}<p>{{.Rx.Doctor.Address}}</p>{{end}}
      {{if .Rx.Doctor.Phone}}<p>Tel. {{.Rx.Doctor.Phone}}</p>{{end}}
    </div>
    <div class="right">
      <p class="clinic">e-Prescription</p>
      <p class="mono">{{.Rx.ID}}</p>
      {{if gt .Rx.Parts 1}}<p>Part {{.Rx.Part}} of {{.Rx.Parts}} of order {{.Rx.Order}}</p>{{end}}
    </div>
  </header>
  <p class="doc"><strong>{{.Rx.Doctor.Name}}{{if .Rx.Doctor.Qualification}}, {{.Rx.Doctor.Qualification}}{{end}}</strong><br>
  Registration / licence no. {{.Rx.Doctor.RegNo}}{{if .Rx.Doctor.Council}} ({{.Rx.Doctor.Council}}){{end}}{{if .Rx.Doctor.PTR}} · PTR no. {{.Rx.Doctor.PTR}}{{end}}</p>
  <p class="pt"><span>Patient: <strong>{{.Rx.Patient.Name}}</strong>{{if .Rx.Patient.Age}} · Age {{.Rx.Patient.Age}}{{end}}{{if .Rx.Patient.Sex}} · Sex {{.Rx.Patient.Sex}}{{end}}</span><span>Issued {{issued .Rx}}</span></p>
  <p class="banner">{{banner .Rx}}</p>
  {{if .Rx.Supersedes}}<p class="banner">This corrects and replaces prescription {{.Rx.Supersedes}}, which must not be dispensed.</p>{{end}}
  <h1>Rx</h1>
  <ol class="rxlines">
  {{range .Lines}}<li><strong>{{.Line.Generic}} {{.Strength}} {{.Line.Form}}</strong>{{if .Line.Brand}} ({{.Line.Brand}}){{end}}<br>
    Take {{.Dose}}, {{.Frequency}}, {{.Duration}}{{if .Line.Route}}, {{.Line.Route}}{{end}}<br>
    <strong>Quantity: {{.QtyText}}</strong>{{if .Line.Note}}<br>Note: {{.Line.Note}}{{end}}</li>
  {{end}}
  </ol>
  <div class="qrrow">
    <img class="qr" src="/api/rx/{{.Rx.ID}}/qr.svg" alt="QR code carrying signed prescription {{.Rx.ID}}">
    <div class="qrnote">
      <p>For the pharmacy: scan this code with the Open MSME e-Prescription QR Handoff tool. It shows the exact medicine, dose and quantity, and checks the doctor's signature against the key you registered.</p>
      <p>Doctor's key fingerprint: <span class="mono">{{.Rx.KeyID}}</span></p>
      <p>The printed words are a copy. If they ever differ from what the code shows, the code is what the doctor signed.</p>
      <p>Anyone who scans this code can read the patient's name and medicines.</p>
    </div>
  </div>
  <p class="sigline">Doctor's signature</p>
  <p class="small">{{.SigNote}} Validity rule stamped at issue: {{.Rx.ValidBasis}}</p>
  <p class="noprint"><a href="/">Back to the tool</a> · use your browser's Print command to print this page.</p>
</main>
</body>
</html>
`))

func (s *Server) handlePrint(w http.ResponseWriter, r *http.Request) {
	is, ok := s.issued(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, errors.New("no prescription with that number was issued here"))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = printPage.Execute(w, map[string]any{"Rx": is.Rx, "Lines": describe(is.Rx), "SigNote": sigNote})
}
