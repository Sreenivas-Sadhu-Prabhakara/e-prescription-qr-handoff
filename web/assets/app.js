/* e-Prescription QR Handoff — the local interface.
 *
 * Every rule lives in the Go package behind /api: parsing numbers, splitting
 * antibiotics off, validity, signatures, what is left to dispense. This file
 * sends what was typed and draws the answers. It never works out a quantity or
 * a date itself, so there is no second copy of a rule to drift.
 *
 * Everything is built with createElement and textContent: a patient's name or
 * a note is whatever was typed, and it goes into the page as text only. */
(function () {
  "use strict";

  function el(tag, className, text) {
    var node = document.createElement(tag);
    if (className) node.className = className;
    if (text !== undefined && text !== null) node.textContent = String(text);
    return node;
  }
  function clear(node) { while (node.firstChild) node.removeChild(node.firstChild); }
  function byId(id) { return document.getElementById(id); }
  function flash(message, level) {
    var box = byId("flash");
    box.textContent = message || "";
    if (level) box.setAttribute("data-level", level); else box.removeAttribute("data-level");
    box.hidden = !message;
  }
  function fail(err) { flash(err && err.message ? err.message : String(err), "bad"); }

  function api(method, path, body) {
    var options = { method: method, headers: {} };
    if (body !== undefined) {
      options.headers["Content-Type"] = "application/json";
      options.body = JSON.stringify(body);
    }
    return fetch(path, options).then(function (response) {
      return response.json().then(function (payload) {
        if (!response.ok) {
          var e = new Error((payload && payload.error) || ("the tool returned " + response.status));
          e.payload = payload; e.status = response.status;
          throw e;
        }
        return payload;
      });
    });
  }

  function kv(parent, label, value, cls) {
    var row = el("div", "kv" + (cls ? " " + cls : ""));
    row.appendChild(el("span", "k", label));
    row.appendChild(el("span", "v", value));
    parent.appendChild(row);
    return row;
  }

  function niceDay(day) {
    if (!day) return "";
    var p = day.split("-");
    var d = new Date(Date.UTC(+p[0], +p[1] - 1, +p[2]));
    return d.toLocaleDateString("en-GB", { weekday: "short", day: "numeric", month: "short", year: "numeric", timeZone: "UTC" });
  }
  function niceTime(stamp) {
    if (!stamp) return "";
    var d = new Date(stamp);
    if (isNaN(d)) return stamp;
    return d.toLocaleString("en-GB", { day: "numeric", month: "short", year: "numeric", hour: "2-digit", minute: "2-digit" });
  }

  var state = null;
  var supersedes = "";

  /* ---------- tabs ---------- */

  function showTab(name) {
    document.querySelectorAll("[data-tab]").forEach(function (b) {
      b.setAttribute("aria-pressed", b.getAttribute("data-tab") === name ? "true" : "false");
    });
    document.querySelectorAll(".panel").forEach(function (p) { p.hidden = p.id !== "panel-" + name; });
    if (name === "scan") byId("scan-text").focus();
  }
  document.querySelectorAll("[data-tab]").forEach(function (b) {
    b.addEventListener("click", function () { flash(""); showTab(b.getAttribute("data-tab")); });
  });

  /* ---------- state ---------- */

  function load() {
    return api("GET", "api/state").then(function (s) { state = s; render(); }).catch(fail);
  }

  function render() {
    byId("data-file").textContent = state.dataFile;
    byId("data-path").textContent = state.dataFile;
    byId("key-path").textContent = state.keyFile;
    byId("write-market").textContent = "· issuing under " + (state.market === "IN" ? "India" : "Philippines") + " settings";
    renderBlockers();
    renderSettings();
    renderIssued();
    renderRegister();
    renderTrusted();
    if (!byId("lines").children.length) addLine();
  }

  function renderBlockers() {
    var box = byId("write-blockers");
    clear(box);
    var items = state.doctorGaps.map(function (p) { return p.message; });
    if (state.validityReady) items.push(state.validityReady);
    box.hidden = !items.length;
    if (!items.length) return;
    box.appendChild(el("p", "strong", "Nothing can be issued until these are done in Settings & keys:"));
    var ul = el("ul");
    items.forEach(function (m) { ul.appendChild(el("li", "", m)); });
    box.appendChild(ul);
  }

  /* ---------- the prescription form ---------- */

  var lineFields = [
    ["generic", "Generic name", "text", "e.g. amoxicillin"],
    ["brand", "Brand", "text", "optional"],
    ["class", "Kind of medicine", "class"],
    ["strength", "Strength", "text", "e.g. 500 or 0.5"],
    ["strengthUnit", "Strength unit", "unit"],
    ["form", "Form", "text", "tablet, capsule, syrup…"],
    ["route", "Route", "text", "optional, e.g. oral"],
    ["dose", "Dose each time", "text", "e.g. 1 or 0.5"],
    ["doseUnit", "Dose unit", "text", "tablet, mL…"],
    ["perDay", "Times a day", "text", "0 = as directed"],
    ["days", "For how many days", "text", "0 = no fixed duration"],
    ["qty", "Quantity to dispense", "text", "whole number"],
    ["qtyUnit", "Quantity unit", "text", "tablets, bottle…"],
    ["note", "Instructions", "text", "optional, e.g. after food"]
  ];
  var lineSeq = 0;

  function addLine(values) {
    values = values || {};
    var box = byId("lines");
    if (box.children.length >= state.maxLines) { flash("At most " + state.maxLines + " medicines on one order.", "bad"); return; }
    lineSeq++;
    var card = el("fieldset", "rxline");
    var legend = el("legend", "", "Medicine");
    card.appendChild(legend);
    var grid = el("div", "linegrid");
    lineFields.forEach(function (f) {
      var id = "l" + lineSeq + "-" + f[0];
      var field = el("div", "field f-" + f[0]);
      var label = el("label", "", f[1]);
      label.htmlFor = id;
      field.appendChild(label);
      var input;
      if (f[2] === "class") {
        input = el("select");
        [["", "Choose…"], ["other", "Not an antimicrobial"], ["antimicrobial", "Antibiotic, anti-infective or antiviral"], ["controlled", "Dangerous drug / narcotic / psychotropic / Schedule X"]].forEach(function (o) {
          var opt = el("option", "", o[1]); opt.value = o[0]; input.appendChild(opt);
        });
      } else if (f[2] === "unit") {
        input = el("select");
        var blank = el("option", "", "Choose…"); blank.value = ""; input.appendChild(blank);
        state.strengthUnits.forEach(function (u) { var opt = el("option", "", u); opt.value = u; input.appendChild(opt); });
      } else {
        input = el("input");
        input.type = "text";
        input.placeholder = f[3] || "";
        input.maxLength = 80;
        if (["strength", "dose", "perDay", "days", "qty"].indexOf(f[0]) >= 0) input.inputMode = "decimal";
      }
      input.id = id;
      input.setAttribute("data-k", f[0]);
      if (values[f[0]] !== undefined) input.value = values[f[0]];
      field.appendChild(input);
      field.appendChild(el("span", "err"));
      grid.appendChild(field);
    });
    card.appendChild(grid);
    var remove = el("button", "btn ghost small", "Remove this medicine");
    remove.type = "button";
    remove.addEventListener("click", function () { card.remove(); numberLines(); });
    card.appendChild(remove);
    box.appendChild(card);
    numberLines();
  }

  function numberLines() {
    Array.prototype.forEach.call(byId("lines").children, function (card, i) {
      card.querySelector("legend").textContent = "Medicine " + (i + 1);
    });
  }

  function readOrder() {
    var lines = [];
    Array.prototype.forEach.call(byId("lines").children, function (card) {
      var line = {};
      card.querySelectorAll("[data-k]").forEach(function (input) { line[input.getAttribute("data-k")] = input.value; });
      lines.push(line);
    });
    return { patient: { n: byId("pt-name").value, a: byId("pt-age").value, s: byId("pt-sex").value }, lines: lines, supersedes: supersedes };
  }

  function showProblems(problems) {
    document.querySelectorAll("#rx-form .err").forEach(function (e) { e.textContent = ""; });
    document.querySelectorAll("#rx-form [aria-invalid]").forEach(function (e) { e.removeAttribute("aria-invalid"); });
    var cards = byId("lines").children;
    var general = [];
    problems.forEach(function (p) {
      var input = null;
      if (p.line >= 0 && cards[p.line]) input = cards[p.line].querySelector('[data-k="' + p.field + '"]');
      else if (p.field === "patientName") input = byId("pt-name");
      else if (p.field === "patientAge") input = byId("pt-age");
      if (input) {
        input.setAttribute("aria-invalid", "true");
        var err = input.parentNode.querySelector(".err");
        if (err) { err.textContent = p.message; return; }
      }
      general.push((p.line >= 0 ? "Medicine " + (p.line + 1) + ": " : "") + p.message);
    });
    return general;
  }

  function renderPreview(pv) {
    var out = byId("preview-out");
    clear(out);
    var general = showProblems(pv.problems || []);
    var stops = (pv.blocking || []).concat(general);
    if (pv.problems && pv.problems.length) stops.unshift(pv.problems.length + " thing(s) to fix, marked beside the fields above.");
    if (stops.length) {
      var box = el("div", "verdict bad");
      box.appendChild(el("p", "big", "Not ready to issue"));
      var ul = el("ul");
      stops.forEach(function (m) { ul.appendChild(el("li", "", m)); });
      box.appendChild(ul);
      out.appendChild(box);
      return;
    }
    var plan = el("div", "verdict ok");
    plan.appendChild(el("p", "big", pv.plan.length === 1 ? "One prescription will be issued" : pv.plan.length + " prescriptions will be issued"));
    pv.plan.forEach(function (part, i) {
      var p = el("p", "", (pv.plan.length > 1 ? (i + 1) + ". " : "") +
        (part.kind === "antimicrobial" ? "Antibiotic / anti-infective / antiviral prescription: " : "Prescription: ") +
        part.medicines.join(", ") + ". Dispensable through " + niceDay(part.lastValidDay) + " (" + part.validDays + " days, the day of issue is day 1).");
      plan.appendChild(p);
    });
    out.appendChild(plan);
    var confirm = null;
    if (pv.warnings.length) {
      var warn = el("div", "verdict warn");
      warn.appendChild(el("p", "big", "Check these before issuing"));
      var ul2 = el("ul");
      pv.warnings.forEach(function (w) { ul2.appendChild(el("li", "", w.message)); });
      warn.appendChild(ul2);
      var row = el("div", "check");
      confirm = el("input"); confirm.type = "checkbox"; confirm.id = "confirm-warnings";
      var lab = el("label", "", "I have checked each of these and the prescription is right as written");
      lab.htmlFor = "confirm-warnings";
      row.appendChild(confirm); row.appendChild(lab);
      warn.appendChild(row);
      out.appendChild(warn);
    }
    var btns = el("div", "btnrow");
    var issue = el("button", "btn primary", "Sign and issue");
    issue.type = "button";
    issue.addEventListener("click", function () {
      if (confirm && !confirm.checked) { flash("Tick the box to confirm the warnings first.", "bad"); return; }
      issue.disabled = true;
      api("POST", "api/issue", { order: readOrder(), confirmWarnings: !!(confirm && confirm.checked) }).then(function (res) {
        flash("Issued " + res.ids.join(" and ") + ". Give the patient the printed page or show them the QR.", "ok");
        clearForm();
        return load().then(function () { showTab("issued"); res.ids.forEach(openIssued); });
      }).catch(function (e) {
        issue.disabled = false;
        if (e.payload && e.payload.preview) renderPreview(e.payload.preview);
        fail(e);
      });
    });
    btns.appendChild(issue);
    out.appendChild(btns);
  }

  byId("add-line").addEventListener("click", function () { addLine(); });
  byId("preview").addEventListener("click", function () {
    flash("");
    api("POST", "api/preview", readOrder()).then(renderPreview).catch(fail);
  });
  // Any edit makes the last check stale: it must be run again before issuing.
  byId("rx-form").addEventListener("input", function () { clear(byId("preview-out")); });
  byId("rx-form").addEventListener("change", function () { clear(byId("preview-out")); });

  function clearForm() {
    byId("rx-form").reset();
    clear(byId("lines"));
    clear(byId("preview-out"));
    supersedes = "";
    byId("supersede-banner").hidden = true;
    addLine();
  }
  byId("clear-form").addEventListener("click", clearForm);

  function startCorrection(id) {
    api("GET", "api/rx/" + encodeURIComponent(id)).then(function (res) {
      clearForm();
      clear(byId("lines"));
      supersedes = id;
      byId("pt-name").value = res.rx.pa.n || "";
      byId("pt-age").value = res.rx.pa.a || "";
      byId("pt-sex").value = res.rx.pa.s || "";
      res.inputs.forEach(function (v) { addLine(v); });
      var b = byId("supersede-banner");
      b.textContent = "Correcting " + id + ". The new prescription will name it as replaced. Tell the patient to discard the old code.";
      b.hidden = false;
      showTab("write");
    }).catch(fail);
  }

  /* ---------- issued ---------- */

  var openCards = {};

  function renderIssued() {
    var list = byId("issued-list");
    clear(list);
    byId("issued-empty").hidden = state.issued.length > 0;
    var w = byId("old-key-warning");
    w.hidden = !state.oldKeyIssued;
    w.textContent = state.oldKeyIssued ? state.oldKeyIssued + " prescription(s) below were signed with an earlier key than this install now holds. Pharmacies that registered only the new key card will not verify them." : "";
    state.issued.forEach(function (is) {
      var card = el("article", "item");
      card.id = "issued-" + is.id;
      var head = el("div", "itemhead");
      head.appendChild(el("span", "mono", is.id));
      if (is.kind === "antimicrobial") head.appendChild(el("span", "chip amber", "antimicrobial"));
      if (is.supersededBy.length) head.appendChild(el("span", "chip red", "replaced by " + is.supersededBy.join(", ")));
      if (is.supersedes) head.appendChild(el("span", "chip", "corrects " + is.supersedes));
      card.appendChild(head);
      kv(card, "Patient", is.patient);
      kv(card, "Medicines", is.medicines.join("; "));
      kv(card, "Issued", niceTime(is.issued) + (is.parts > 1 ? " · part " + is.part + " of " + is.parts : ""));
      kv(card, "Dispensable through", niceDay(is.lastValidDay));
      var btns = el("div", "btnrow");
      var show = el("button", "btn ghost small", "Show the QR");
      show.type = "button";
      show.addEventListener("click", function () { openIssued(is.id); });
      btns.appendChild(show);
      var print = el("a", "btn ghost small", "Print");
      print.href = "print/" + encodeURIComponent(is.id); print.target = "_blank"; print.rel = "noopener";
      btns.appendChild(print);
      var pdf = el("button", "btn ghost small", "Download PDF");
      pdf.type = "button";
      pdf.addEventListener("click", function () { downloadPDF(is.id); });
      btns.appendChild(pdf);
      var fix = el("button", "btn ghost small", "Correct");
      fix.type = "button";
      fix.addEventListener("click", function () { startCorrection(is.id); });
      btns.appendChild(fix);
      card.appendChild(btns);
      card.appendChild(el("div", "qrslot"));
      list.appendChild(card);
      if (openCards[is.id]) openIssued(is.id);
    });
  }

  function openIssued(id) {
    var card = byId("issued-" + id);
    if (!card) return;
    openCards[id] = true;
    var slot = card.querySelector(".qrslot");
    clear(slot);
    var img = el("img", "qr");
    img.src = "api/rx/" + encodeURIComponent(id) + "/qr.svg";
    img.alt = "QR code carrying signed prescription " + id;
    slot.appendChild(img);
    slot.appendChild(el("p", "hint", "Signed with key " + (state.fingerprint || "") + ". The patient can photograph this screen; the pharmacy scans the photo or the printed page."));
  }

  // The PDF is fetched first so a refusal (a name the PDF fonts cannot print)
  // shows as a message rather than a broken download.
  function downloadPDF(id) {
    fetch("api/rx/" + encodeURIComponent(id) + "/pdf").then(function (r) {
      if (!r.ok) return r.json().then(function (p) { throw new Error(p.error); });
      return r.blob().then(function (b) {
        var a = el("a"); a.href = URL.createObjectURL(b); a.download = id + ".pdf";
        document.body.appendChild(a); a.click(); a.remove();
        setTimeout(function () { URL.revokeObjectURL(a.href); }, 2000);
      });
    }).catch(fail);
  }

  /* ---------- scan ---------- */

  var pharmacistName = "";

  function scan(text) {
    flash("");
    return api("POST", "api/scan", { text: text }).then(renderScan).catch(function (e) {
      renderScan({ status: "conflict", message: e.message });
    });
  }

  byId("scan-form").addEventListener("submit", function (ev) {
    ev.preventDefault();
    scan(byId("scan-text").value);
  });

  function renderScan(res) {
    var out = byId("scan-out");
    clear(out);
    if (res.status !== "verified") {
      var bad = el("div", "verdict bad");
      bad.appendChild(el("p", "big", res.message));
      if (res.claimedDoctor) {
        bad.appendChild(el("p", "", "The code claims to be from " + (res.claimedDoctor.n || "(no name)") + ", licence " + (res.claimedDoctor.r || "(none)") + ", key " + res.keyId + ". That claim is unverified."));
      }
      out.appendChild(bad);
      return;
    }
    var p = res.rx, a = res.assessment;
    var top = el("div", "verdict " + (a.blocks.length ? "bad" : (a.complete ? "warn" : "ok")));
    if (a.blocks.length) {
      top.appendChild(el("p", "big", "Do not dispense"));
      var ul = el("ul");
      a.blocks.forEach(function (b) { ul.appendChild(el("li", "", b)); });
      top.appendChild(ul);
    } else if (a.complete) {
      top.appendChild(el("p", "big", "Already dispensed in full at this pharmacy"));
    } else {
      top.appendChild(el("p", "big", "Signature verified · dispensable today"));
    }
    top.appendChild(el("p", "", res.message + " Registered: " + (res.signer.howChecked || "") + "."));
    out.appendChild(top);

    var info = el("div", "item");
    kv(info, "Prescription", p.id + (p.pts > 1 ? " (part " + p.pt + " of " + p.pts + ")" : ""));
    kv(info, "Doctor", p.dr.n + (p.dr.q ? ", " + p.dr.q : "") + " · licence " + p.dr.r + (p.dr.c ? " (" + p.dr.c + ")" : "") + (p.dr.p ? " · PTR " + p.dr.p : ""));
    kv(info, "Patient", p.pa.n + (p.pa.a ? " · " + p.pa.a : "") + (p.pa.s ? " · " + p.pa.s : ""));
    kv(info, "Issued", niceTime(p.t));
    kv(info, "Dispensable through", niceDay(p.vt) + " (" + p.vd + " days) · judged on " + niceDay(a.today), a.expired ? "bad" : "");
    kv(info, "Validity rule the doctor's install applied", p.vb);
    if (p.sup) kv(info, "Replaces", p.sup + " — do not dispense from that one");
    if (a.replacedUsed.length) kv(info, "Warning", "The prescription this replaces was already partly dispensed here: check the register before dispensing again.", "bad");
    kv(info, "First scanned here", niceTime(res.firstSeen));
    out.appendChild(info);

    a.lines.forEach(function (ls, i) {
      var l = ls.line;
      var card = el("article", "item medline");
      card.appendChild(el("p", "medname", l.g + " " + ls.strength + " " + l.f + (l.b ? " (" + l.b + ")" : "")));
      card.appendChild(el("p", "chipline", l.c === "antimicrobial" ? "The doctor classed this as an antibiotic, anti-infective or antiviral." : "The doctor classed this as not an antimicrobial. If it is one, do not dispense on this prescription."));
      kv(card, "Dose", "Take " + ls.dose + ", " + ls.frequency + ", " + ls.duration + (l.r ? ", " + l.r : ""));
      kv(card, "Quantity prescribed", ls.qtyText, "qty");
      if (l.n) kv(card, "Instructions", l.n);
      kv(card, "Dispensed here so far", ls.dispensed + " " + l.qu);
      kv(card, "Left to dispense", ls.remaining + " " + l.qu, ls.remaining ? "" : "muted");
      if (!a.blocks.length && ls.remaining > 0) card.appendChild(dispenseForm(p, i, ls));
      out.appendChild(card);
    });
    out.appendChild(el("p", "note", "This counts only what was dispensed at this pharmacy. Another pharmacy may already have dispensed from the same code, and this tool has no way to know. Mark the patient's printed copy when you dispense, as you would a paper prescription."));
  }

  function dispenseForm(p, i, ls) {
    var form = el("form", "dispense");
    var n = "d" + i + "-";
    function field(key, label, value, mode) {
      var f = el("div", "field");
      var lab = el("label", "", label); lab.htmlFor = n + key;
      var input = el("input"); input.type = "text"; input.id = n + key; input.value = value || "";
      if (mode) input.inputMode = mode;
      f.appendChild(lab); f.appendChild(input);
      form.appendChild(f);
      return input;
    }
    var qty = field("qty", "Quantity handed over now (" + ls.line.qu + ", up to " + ls.remaining + ")", "", "numeric");
    var who = field("who", "Pharmacist", pharmacistName);
    var note = field("note", "Note (optional)", "");
    var btn = el("button", "btn primary", "Record as dispensed");
    btn.type = "submit";
    form.appendChild(btn);
    form.addEventListener("submit", function (ev) {
      ev.preventDefault();
      pharmacistName = who.value;
      btn.disabled = true;
      api("POST", "api/dispense", { rxId: p.id, line: i, qty: qty.value, pharmacist: who.value, note: note.value }).then(function () {
        var done = "Recorded: " + qty.value + " " + ls.line.qu + " of " + ls.line.g + ".";
        return load().then(function () { return scan(byId("scan-text").value || ""); }).then(function () { flash(done, "ok"); });
      }).catch(function (e) { btn.disabled = false; fail(e); });
    });
    return form;
  }

  /* camera and photo, where the browser has a barcode detector */
  var detector = null;
  try { if ("BarcodeDetector" in window) detector = new window.BarcodeDetector({ formats: ["qr_code"] }); } catch (e) { detector = null; }
  if (!detector) {
    byId("camera-btn").disabled = true;
    byId("camera-note").textContent = "This browser has no built-in QR reader, so the camera and photo buttons cannot work here. Use a handheld scanner, or paste the text from a phone's scanner app.";
    byId("photo-input").disabled = true;
    byId("photo-input").previousElementSibling.classList.add("disabled");
  }

  function useCode(text) {
    byId("scan-text").value = text;
    scan(text);
  }

  var stream = null;
  byId("camera-btn").addEventListener("click", function () {
    var video = byId("camera");
    if (stream) { stopCamera(); return; }
    if (!navigator.mediaDevices || !navigator.mediaDevices.getUserMedia) { flash("This browser cannot open the camera.", "bad"); return; }
    navigator.mediaDevices.getUserMedia({ video: { facingMode: "environment" } }).then(function (s) {
      stream = s; video.srcObject = s; video.hidden = false; video.play();
      byId("camera-btn").textContent = "Stop the camera";
      (function tick() {
        if (!stream) return;
        detector.detect(video).then(function (codes) {
          if (codes.length) { stopCamera(); useCode(codes[0].rawValue); return; }
          setTimeout(tick, 250);
        }).catch(function () { setTimeout(tick, 500); });
      })();
    }).catch(function (e) { flash("The camera could not be opened: " + e.message, "bad"); });
  });
  function stopCamera() {
    if (stream) stream.getTracks().forEach(function (t) { t.stop(); });
    stream = null;
    byId("camera").hidden = true;
    byId("camera-btn").textContent = "Use the camera";
  }

  byId("photo-input").addEventListener("change", function () {
    var file = this.files && this.files[0];
    if (!file || !detector) return;
    createImageBitmap(file).then(function (img) { return detector.detect(img); }).then(function (codes) {
      if (!codes.length) throw new Error("No QR code was found in that photo. Take it straight on, closer, with the whole code in the picture.");
      useCode(codes[0].rawValue);
    }).catch(fail);
    this.value = "";
  });

  /* ---------- register ---------- */

  function renderRegister() {
    var list = byId("register-list");
    clear(list);
    byId("register-empty").hidden = state.events.length > 0;
    state.events.forEach(function (e) {
      var voided = state.voided && state.voided[e.seq];
      var card = el("article", "item" + (voided ? " voided" : ""));
      var head = el("div", "itemhead");
      head.appendChild(el("span", "mono", "#" + e.seq));
      head.appendChild(el("span", "chip" + (e.kind === "void" ? " red" : " green"), e.kind === "void" ? "void of #" + e.voids : "dispensed"));
      if (voided) head.appendChild(el("span", "chip red", "voided later"));
      card.appendChild(head);
      kv(card, "Recorded", niceTime(e.recordedAt));
      kv(card, "Prescription", e.rxId + " · line " + (e.line + 1));
      kv(card, "Patient", e.patient);
      kv(card, "Medicine", e.generic + " " + e.strength);
      kv(card, e.kind === "void" ? "Quantity cancelled" : "Quantity", e.qty + " " + e.qtyUnit + " of " + e.prescribed + " prescribed");
      kv(card, "Doctor", e.doctor + " · key " + e.keyId);
      kv(card, "Pharmacist", e.pharmacist);
      if (e.note) kv(card, e.kind === "void" ? "Reason" : "Note", e.note);
      if (e.kind === "dispense" && !voided) card.appendChild(voidForm(e));
      list.appendChild(card);
    });
  }

  function voidForm(e) {
    var det = el("details", "voidbox");
    det.appendChild(el("summary", "", "Void this entry"));
    var form = el("form");
    var n = "v" + e.seq + "-";
    var inputs = {};
    [["who", "Pharmacist"], ["why", "Reason"]].forEach(function (f) {
      var field = el("div", "field");
      var lab = el("label", "", f[1]); lab.htmlFor = n + f[0];
      var input = el("input"); input.type = "text"; input.id = n + f[0];
      if (f[0] === "who") input.value = pharmacistName;
      field.appendChild(lab); field.appendChild(input); form.appendChild(field);
      inputs[f[0]] = input;
    });
    var btn = el("button", "btn ghost small", "Record the void");
    btn.type = "submit";
    form.appendChild(btn);
    form.addEventListener("submit", function (ev) {
      ev.preventDefault();
      api("POST", "api/void", { seq: e.seq, pharmacist: inputs.who.value, reason: inputs.why.value }).then(function (s) {
        state = s; render(); flash("Entry #" + e.seq + " voided by a new entry.", "ok");
      }).catch(fail);
    });
    det.appendChild(form);
    return det;
  }

  /* ---------- settings ---------- */

  function renderSettings() {
    var d = state.doctor || {};
    byId("market").value = state.market;
    byId("d-name").value = d.n || ""; byId("d-reg").value = d.r || ""; byId("d-council").value = d.c || "";
    byId("d-qual").value = d.q || ""; byId("d-ptr").value = d.p || ""; byId("d-clinic").value = d.cl || "";
    byId("d-address").value = d.a || ""; byId("d-phone").value = d.ph || "";

    var v = state.validity;
    byId("v-anti").value = v.antimicrobialDays ? String(v.antimicrobialDays) : "";
    byId("v-other").value = v.otherDays ? String(v.otherDays) : "";
    var box = byId("validity-status");
    clear(box);
    var p = el("p", "basisline");
    p.appendChild(el("span", "basis " + (v.sourced ? "statute" : "convention"), v.sourced ? "sourced" : "unverified: check current rules"));
    p.appendChild(document.createTextNode(" " + v.basis + " "));
    if (v.source) {
      var a = el("a", "", "source"); a.href = v.source; a.rel = "noopener noreferrer";
      p.appendChild(a);
    }
    box.appendChild(p);
    box.appendChild(el("p", v.confirmedAt ? "okline" : "badline", v.confirmedAt ? "Confirmed by you on " + niceTime(v.confirmedAt) + ". Every prescription carries the figure it was issued under." : "Not confirmed: issuing is blocked until you check these figures and press the button."));

    var mk = byId("mykey");
    clear(mk);
    if (!state.fingerprint) {
      mk.appendChild(el("p", "hint", "No signing key yet. One is made the first time you issue, or now:"));
      var make = el("button", "btn ghost", "Make the signing key");
      make.type = "button";
      make.addEventListener("click", function () { api("POST", "api/keycard").then(function (s) { state = s; render(); }).catch(fail); });
      mk.appendChild(make);
      return;
    }
    mk.appendChild(el("p", "fp", "Fingerprint " + state.fingerprint));
    mk.appendChild(el("p", "hint", "Give each pharmacy this key card, and read them the fingerprint yourself (in person or on a call you made) so they can compare it. Never send the key card attached to a prescription."));
    var img = el("img", "qr small"); img.src = "api/keycard.svg"; img.alt = "QR code of this clinic's key card";
    mk.appendChild(img);
    var pre = el("pre", "", state.keyCard); pre.tabIndex = 0;
    mk.appendChild(pre);
  }

  byId("settings-form").addEventListener("submit", function (ev) {
    ev.preventDefault();
    var body = { market: byId("market").value, doctor: {
      n: byId("d-name").value, r: byId("d-reg").value, c: byId("d-council").value, q: byId("d-qual").value,
      p: byId("d-ptr").value, cl: byId("d-clinic").value, a: byId("d-address").value, ph: byId("d-phone").value } };
    api("PUT", "api/settings", body).then(function (s) { state = s; render(); flash("Saved.", "ok"); }).catch(fail);
  });
  byId("market").addEventListener("change", function () {
    byId("settings-form").requestSubmit();
  });
  byId("validity-form").addEventListener("submit", function (ev) {
    ev.preventDefault();
    api("PUT", "api/validity", { antimicrobialDays: byId("v-anti").value, otherDays: byId("v-other").value })
      .then(function (s) { state = s; render(); flash("Saved. Confirm the figures before issuing.", "ok"); }).catch(fail);
  });
  byId("confirm-validity").addEventListener("click", function () {
    api("POST", "api/validity/confirm").then(function (s) { state = s; render(); flash("Validity figures confirmed.", "ok"); }).catch(fail);
  });

  function renderTrusted() {
    var list = byId("trusted-list");
    clear(list);
    if (!state.trusted.length) { list.appendChild(el("p", "empty", "No doctor registered yet: every scan will read as not verified.")); return; }
    state.trusted.forEach(function (k) {
      var card = el("article", "item" + (k.retiredAt ? " voided" : ""));
      var head = el("div", "itemhead");
      head.appendChild(el("span", "", k.label));
      head.appendChild(el("span", "chip" + (k.retiredAt ? " red" : " green"), k.retiredAt ? "retired" : "accepted"));
      card.appendChild(head);
      kv(card, "Fingerprint", k.fingerprint);
      kv(card, "How confirmed", k.howChecked);
      kv(card, "Registered", niceTime(k.addedAt) + (k.retiredAt ? " · retired " + niceTime(k.retiredAt) : ""));
      if (!k.retiredAt) {
        var b = el("button", "btn ghost small", "Retire this key");
        b.type = "button";
        b.addEventListener("click", function () {
          api("POST", "api/trusted/retire", { fingerprint: k.fingerprint }).then(function (s) { state = s; render(); flash("Key retired: its prescriptions no longer verify here.", "ok"); }).catch(fail);
        });
        card.appendChild(b);
      }
      list.appendChild(card);
    });
  }

  function inspectCard() {
    var fp = byId("t-fp");
    return api("POST", "api/keycard/inspect", { card: byId("t-card").value }).then(function (r) {
      fp.textContent = "Fingerprint " + r.fingerprint + " — compare it with the doctor's own copy.";
      fp.hidden = false;
    }).catch(function (e) { fp.hidden = true; fail(e); });
  }
  byId("t-inspect").addEventListener("click", inspectCard);
  byId("t-card").addEventListener("change", function () { byId("t-compared").checked = false; inspectCard(); });
  byId("trust-form").addEventListener("submit", function (ev) {
    ev.preventDefault();
    api("POST", "api/trusted", { label: byId("t-label").value, card: byId("t-card").value, howChecked: byId("t-how").value, compared: byId("t-compared").checked })
      .then(function (s) { state = s; byId("trust-form").reset(); byId("t-fp").hidden = true; render(); flash("Doctor registered.", "ok"); }).catch(fail);
  });

  load();
})();
