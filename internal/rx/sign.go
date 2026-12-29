package rx

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// What the signature proves, and what it does not
//
// The doctor's install holds an Ed25519 key. Every prescription is signed over
// the exact JSON bytes that travel in the QR, so a pharmacy holding the
// doctor's public key can establish two things and only these two: the text
// came from whoever holds that key, and not one character of it has changed.
//
// It does not prove that the holder is a licensed doctor; that rests on how the
// pharmacy obtained the key (from the doctor, and compared by fingerprint). It
// is not a certificate-authority digital signature of the kind India's IT Act
// 2000 or the Philippines' E-Commerce Act may require. And it does not hide
// anything: anyone who scans the QR reads the patient's name and medicines.
//
// A QR that carries its own public key proves nothing, because anyone can make
// a key. The verifier below never takes the key from the text it is checking.

// Prefix starts every prescription QR; KeyPrefix starts a doctor's key card.
const (
	Prefix    = "OMRX1."
	KeyPrefix = "OMRXKEY1."
)

// sigDomain separates these signatures from any other use of the same key.
const sigDomain = "openmsme-rx-v1\n"

// Fingerprint renders a public key as sixteen hex digits in groups of four,
// short enough to read aloud over the phone and compare.
func Fingerprint(public ed25519.PublicKey) string {
	sum := sha256.Sum256(public)
	h := strings.ToUpper(hex.EncodeToString(sum[:8]))
	return h[0:4] + "-" + h[4:8] + "-" + h[8:12] + "-" + h[12:16]
}

// Sign produces the text the QR carries: prefix, the JSON, and the signature.
func Sign(p Prescription, private ed25519.PrivateKey) (string, error) {
	raw, err := json.Marshal(p)
	if err != nil {
		return "", fmt.Errorf("could not encode the prescription: %w", err)
	}
	sig := ed25519.Sign(private, append([]byte(sigDomain), raw...))
	return Prefix + base64.RawURLEncoding.EncodeToString(raw) + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

// KeyCard is the text a doctor hands a pharmacy so it can verify them.
func KeyCard(public ed25519.PublicKey) string {
	return KeyPrefix + base64.RawURLEncoding.EncodeToString(public)
}

// ParseKeyCard reads a key card back.
func ParseKeyCard(text string) (ed25519.PublicKey, error) {
	t := strings.TrimSpace(text)
	if !strings.HasPrefix(t, KeyPrefix) {
		if strings.HasPrefix(t, Prefix) {
			return nil, errors.New("this is a prescription, not a doctor's key card")
		}
		return nil, errors.New("this is not a doctor's key card: it should start with " + KeyPrefix)
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(t, KeyPrefix))
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return nil, errors.New("the key card is damaged or incomplete: scan or paste it again")
	}
	return ed25519.PublicKey(raw), nil
}

// Status is the outcome of checking a scanned code, before dates are considered.
type Status string

const (
	// StatusVerified: the signature matches a key this pharmacy registered.
	StatusVerified Status = "verified"
	// StatusUnknownSigner: well-formed, but signed by a key this pharmacy
	// has not registered. Nothing about it can be trusted.
	StatusUnknownSigner Status = "unknown-signer"
	// StatusRetiredSigner: signed by a key the pharmacy has retired.
	StatusRetiredSigner Status = "retired-signer"
	// StatusAltered: a registered key, but the signature does not match the
	// text. Changed after signing, or damaged in scanning.
	StatusAltered Status = "altered"
	// StatusUnreadable: not a prescription code this tool can read.
	StatusUnreadable Status = "unreadable"
)

// TrustedKey is a doctor's key a pharmacy registered.
type TrustedKey struct {
	Fingerprint string `json:"fingerprint"`
	PublicKey   string `json:"publicKey"`
	Label       string `json:"label"`
	HowChecked  string `json:"howChecked"`
	AddedAt     string `json:"addedAt"`
	RetiredAt   string `json:"retiredAt,omitempty"`
}

// Decoded is a scanned code taken apart, before any trust is placed in it.
type Decoded struct {
	JSON      []byte
	Signature []byte
	Rx        Prescription
}

// Decode takes the scanned text apart. Every way it can fail says so: a
// half-scanned code must never come out as an empty prescription.
func Decode(text string) (Decoded, error) {
	t := strings.TrimSpace(text)
	if t == "" {
		return Decoded{}, errors.New("nothing was scanned")
	}
	if strings.HasPrefix(t, KeyPrefix) {
		return Decoded{}, errors.New("this is a doctor's key card, not a prescription: register it under Settings")
	}
	if !strings.HasPrefix(t, Prefix) {
		if strings.HasPrefix(strings.ToUpper(t), Prefix) {
			return Decoded{}, errors.New("the code arrived with its letters' case changed; a handheld scanner set to the wrong keyboard layout or with Caps Lock on does this")
		}
		return Decoded{}, errors.New("this is not an Open MSME e-prescription code (it should start with " + Prefix + ")")
	}
	body, sigText, ok := strings.Cut(strings.TrimPrefix(t, Prefix), ".")
	if !ok || sigText == "" {
		return Decoded{}, errors.New("the code is cut off: the signature is missing. Scan it again")
	}
	raw, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return Decoded{}, errors.New("the code is damaged: scan it again (a handheld scanner must be set to the US keyboard layout)")
	}
	sig, err := base64.RawURLEncoding.DecodeString(sigText)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return Decoded{}, errors.New("the code is cut off or damaged: the signature is incomplete. Scan it again")
	}
	var p Prescription
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return Decoded{}, fmt.Errorf("the prescription inside the code cannot be read: %w", err)
	}
	if p.Format != FormatTag {
		return Decoded{}, fmt.Errorf("the prescription is in format %q, which this version does not read", p.Format)
	}
	if p.ID == "" || p.KeyID == "" || len(p.Lines) == 0 {
		return Decoded{}, errors.New("the prescription inside the code has no identifier, signer or medicines")
	}
	return Decoded{JSON: raw, Signature: sig, Rx: p}, nil
}

// Verify checks the signature against the pharmacy's own registered keys,
// chosen by the key identifier inside the signed text. The key that verifies
// is returned. A key carried in the code itself is never consulted.
func Verify(d Decoded, trusted []TrustedKey) (Status, *TrustedKey) {
	for i := range trusted {
		k := &trusted[i]
		if k.Fingerprint != d.Rx.KeyID {
			continue
		}
		pub, err := base64.StdEncoding.DecodeString(k.PublicKey)
		if err != nil || len(pub) != ed25519.PublicKeySize || Fingerprint(pub) != k.Fingerprint {
			continue
		}
		if !ed25519.Verify(pub, append([]byte(sigDomain), d.JSON...), d.Signature) {
			return StatusAltered, k
		}
		if k.RetiredAt != "" {
			return StatusRetiredSigner, k
		}
		return StatusVerified, k
	}
	return StatusUnknownSigner, nil
}
