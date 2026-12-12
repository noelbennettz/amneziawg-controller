package main

// This file is the certificate half of cert mode: a loader that follows the
// files on disk, so a renewal by certbot or by anything else takes effect on
// the next handshake instead of at the next restart.

import (
	"crypto/tls"
	"log"
	"os"
	"sync"
	"time"
)

// certLoader serves a certificate and key from disk, reloading them when either
// file's modification time moves.
//
// A renewal that fails must not take a working panel down with it: the loader
// keeps the certificate it already had and logs the error, which is what makes
// a half-written PEM from a running certbot a non-event.
type certLoader struct {
	certFile string
	keyFile  string

	mu      sync.Mutex
	cert    *tls.Certificate
	certMod time.Time
	keyMod  time.Time
}

func newCertLoader(certFile, keyFile string) *certLoader {
	return &certLoader{certFile: certFile, keyFile: keyFile}
}

// install hands the loader to the listener as the certificate source.
func (l *certLoader) install(c *tls.Config) {
	c.GetCertificate = l.forClient
}

// forClient is the callback the TLS stack runs on every handshake. It is
// cheap: two stat() calls, and a parse only when something moved.
func (l *certLoader) forClient(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	certInfo, err := os.Stat(l.certFile)
	if err != nil {
		return l.fallback(err)
	}
	keyInfo, err := os.Stat(l.keyFile)
	if err != nil {
		return l.fallback(err)
	}
	if l.cert != nil && certInfo.ModTime().Equal(l.certMod) && keyInfo.ModTime().Equal(l.keyMod) {
		return l.cert, nil
	}

	cert, err := tls.LoadX509KeyPair(l.certFile, l.keyFile)
	if err != nil {
		return l.fallback(err)
	}
	l.cert, l.certMod, l.keyMod = &cert, certInfo.ModTime(), keyInfo.ModTime()
	log.Printf("TLS: loaded the certificate from %s", l.certFile)

	return &cert, nil
}

// fallback is what a reload that failed answers with: the certificate in hand,
// or the error when there never was one.
func (l *certLoader) fallback(err error) (*tls.Certificate, error) {
	if l.cert != nil {
		log.Printf("TLS: keeping the certificate already loaded: %v", err)
		return l.cert, nil
	}

	return nil, err
}
