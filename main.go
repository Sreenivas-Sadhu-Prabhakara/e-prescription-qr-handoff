// Command e-prescription-qr-handoff lets a single-doctor clinic issue a
// structured prescription as a signed QR code and a printable page, and lets
// the pharmacy the patient walks into scan that code, see the exact medicine,
// dose and quantity, check the doctor's signature, and record what it
// dispensed.
//
// It is one binary with no dependencies outside the Go standard library. It
// serves a small web interface on the loopback address and keeps everything in
// a JSON file on the same machine, with the doctor's signing key in a second
// file beside it. It makes no outbound network connection of any kind.
package main

import (
	"embed"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"time"
)

//go:embed web
var webFiles embed.FS

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "address to listen on; loopback only unless you deliberately change it")
	data := flag.String("data", "./e-prescription-qr-handoff-data.json", "path to the local data file; the signing key is kept beside it")
	flag.Parse()
	if err := run(*addr, *data); err != nil {
		log.Fatalf("e-prescription-qr-handoff: %v", err)
	}
}

func run(addr, data string) error {
	store, err := OpenStore(data)
	if err != nil {
		return err
	}
	ui, err := fs.Sub(webFiles, "web")
	if err != nil {
		return fmt.Errorf("could not open the embedded interface: %w", err)
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("could not listen on %s: %w", addr, err)
	}
	server := &http.Server{
		Handler:           NewServer(store, ui),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	out := log.New(os.Stdout, "", 0)
	out.Printf("e-Prescription QR Handoff")
	out.Printf("  open        http://%s", listener.Addr().String())
	out.Printf("  data file   %s", store.Path())
	out.Printf("  signing key %s (made on first use; back it up, never share it)", store.KeyPath())
	out.Printf("  offline     nothing is sent anywhere; stop with Ctrl-C")
	if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
