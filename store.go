package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/sreenivas-sadhu-prabhakara/e-prescription-qr-handoff/internal/rx"
)

// Data is everything one install keeps. A clinic uses the issuing half, a
// pharmacy the dispensing half; a clinic with its own dispensary uses both.
type Data struct {
	Market   rx.Market                 `json:"market"`
	Doctor   rx.Doctor                 `json:"doctor"`
	Validity map[rx.Market]rx.Validity `json:"validity"`
	// Issued is append-only: a mistake is corrected by issuing a new
	// prescription that names the old one, never by editing it.
	Issued []Issued `json:"issued"`

	Trusted []rx.TrustedKey `json:"trusted"`
	// Scanned holds the exact text of every verified prescription this
	// pharmacy has seen, so a later dispense is checked against the signed
	// original and not against anything the browser sends.
	Scanned []Scanned  `json:"scanned"`
	Events  []rx.Event `json:"events"`
}

// Issued is one signed prescription as the clinic issued it.
type Issued struct {
	ID   string          `json:"id"`
	Text string          `json:"text"`
	Rx   rx.Prescription `json:"rx"`
}

// Scanned is one verified prescription as a pharmacy received it.
type Scanned struct {
	ID        string `json:"id"`
	Text      string `json:"text"`
	FirstSeen string `json:"firstSeen"`
}

func newData() *Data {
	return &Data{Market: rx.Philippines, Validity: map[rx.Market]rx.Validity{}}
}

func (d *Data) normalise() {
	if d.Validity == nil {
		d.Validity = map[rx.Market]rx.Validity{}
	}
	for _, m := range []rx.Market{rx.India, rx.Philippines} {
		if _, ok := d.Validity[m]; !ok {
			d.Validity[m] = rx.DefaultValidity(m)
		}
	}
	if !d.Market.Valid() {
		d.Market = rx.Philippines
	}
}

// Store keeps the data in memory and in one JSON file, and the doctor's
// signing key in a second file beside it. Writes go to a temporary file in the
// same directory and are renamed over the old one, so a crash leaves the
// previous good file. Memory changes only after the file is saved.
type Store struct {
	mu      sync.RWMutex
	path    string
	keyPath string
	data    *Data
	key     ed25519.PrivateKey
}

// OpenStore loads the data file and the key file, or starts empty if neither
// exists yet. A file that exists but is empty or damaged is refused: opening
// it as new would hide the loss of a register.
func OpenStore(path string) (*Store, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("data file %s: %w", path, err)
	}
	s := &Store{path: absolute, keyPath: absolute + ".signing-key", data: newData()}
	s.data.normalise()

	raw, err := os.ReadFile(absolute)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, fmt.Errorf("could not read the data file %s: %w", absolute, err)
	case len(raw) == 0:
		return nil, fmt.Errorf("the data file %s is empty: put your backup copy in its place, or delete the file to start a new register", absolute)
	case strings.TrimSpace(string(raw)) == "null": // decodes without error into nothing
		return nil, fmt.Errorf("the data file %s holds no register (it reads \"null\"): put your backup copy in its place, or delete the file to start a new register", absolute)
	default:
		loaded := newData()
		if err := json.Unmarshal(raw, loaded); err != nil {
			return nil, fmt.Errorf("the data file %s is damaged (%v): put your backup copy in its place; the tool will not open it as an empty register", absolute, err)
		}
		loaded.normalise()
		s.data = loaded
	}

	seed, err := os.ReadFile(s.keyPath)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, fmt.Errorf("could not read the signing key %s: %w", s.keyPath, err)
	default:
		b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(seed)))
		if err != nil || len(b) != ed25519.SeedSize {
			return nil, fmt.Errorf("the signing key file %s is damaged: put your backup copy in its place. Deleting it makes a new key, and every pharmacy will then have to register your new key card", s.keyPath)
		}
		s.key = ed25519.NewKeyFromSeed(b)
	}
	return s, nil
}

// Path is where the data file lives.
func (s *Store) Path() string { return s.path }

// KeyPath is where the signing key lives.
func (s *Store) KeyPath() string { return s.keyPath }

// Public returns the doctor's public key, or nil when none has been made.
func (s *Store) Public() ed25519.PublicKey {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.key == nil {
		return nil
	}
	return s.key.Public().(ed25519.PublicKey)
}

// EnsureKey makes the signing key the first time it is needed and saves it,
// readable by its owner only. It is never written into the data file.
func (s *Store) EnsureKey() (ed25519.PrivateKey, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.key != nil {
		return s.key, nil
	}
	_, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		return nil, fmt.Errorf("could not make a signing key: %w", err)
	}
	if err := atomicWrite(s.keyPath, []byte(base64.StdEncoding.EncodeToString(priv.Seed())+"\n")); err != nil {
		return nil, err
	}
	s.key = priv
	return priv, nil
}

// Read runs fn against the data under a read lock. fn must not keep it.
func (s *Store) Read(fn func(d *Data)) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	fn(s.data)
}

// Write runs fn against a copy, saves the copy, and only then makes it the
// data. If fn or the save fails, memory and disk both keep what they had.
func (s *Store) Write(fn func(d *Data) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := json.Marshal(s.data)
	if err != nil {
		return fmt.Errorf("could not copy the data: %w", err)
	}
	next := newData()
	if err := json.Unmarshal(raw, next); err != nil {
		return fmt.Errorf("could not copy the data: %w", err)
	}
	next.normalise()
	if err := fn(next); err != nil {
		return err
	}
	out, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return fmt.Errorf("could not encode the data: %w", err)
	}
	if err := atomicWrite(s.path, append(out, '\n')); err != nil {
		return err
	}
	s.data = next
	return nil
}

// atomicWrite writes a temporary file beside path, flushes it, and renames it
// over path. The file holds patients' names and medicines, or a private key:
// readable by its owner and nobody else.
func atomicWrite(path string, raw []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("could not create %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("could not write beside %s: %w", path, err)
	}
	name := tmp.Name()
	defer os.Remove(name) // harmless once the rename has happened
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return fmt.Errorf("could not set permissions on %s: %w", name, err)
	}
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return fmt.Errorf("could not write %s: %w", name, err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("could not flush %s: %w", name, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("could not close %s: %w", name, err)
	}
	if err := os.Rename(name, path); err != nil {
		return fmt.Errorf("could not replace %s: %w", path, err)
	}
	return nil
}
