package imap

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
)

func TestLoginErrorPreservesCause(t *testing.T) {
	for _, tt := range []struct {
		name        string
		cause, kind error
	}{
		{"disconnect", io.ErrUnexpectedEOF, ErrConnection},
		{"rejected", &imap.Error{Type: imap.StatusResponseTypeNo, Code: imap.ResponseCodeAuthenticationFailed}, ErrAuthentication},
		{"unavailable", &imap.Error{Type: imap.StatusResponseTypeNo, Code: imap.ResponseCodeUnavailable}, ErrUnavailable},
		{"protocol", &imap.Error{Type: imap.StatusResponseTypeBad}, ErrLogin},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := loginError(tt.cause)
			if !errors.Is(err, tt.kind) || !errors.Is(err, tt.cause) {
				t.Fatalf("expected %v wrapping %v, got %v", tt.kind, tt.cause, err)
			}
		})
	}
}

func TestTLSCertificateError(t *testing.T) {
	server := httptest.NewTLSServer(nil)
	defer server.Close()
	client := New(Config{Addr: server.Listener.Addr().String(), Roots: x509.NewCertPool(), Timeout: 5 * time.Second})
	_, err := client.ListFolders(t.Context())
	if _, ok := errors.AsType[*tls.CertificateVerificationError](err); !ok || !errors.Is(err, ErrTLSCertificate) {
		t.Fatalf("expected a wrapped certificate verification error, got %v", err)
	}
}

func TestGreetingTimeout(t *testing.T) {
	// An HTTPS server completes the TLS handshake but never sends an IMAP greeting.
	server := httptest.NewTLSServer(nil)
	defer server.Close()
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	client := New(Config{Addr: server.Listener.Addr().String(), Roots: roots, Timeout: 200 * time.Millisecond})
	_, err := client.ListFolders(t.Context())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline exceeded, got %v", err)
	}
}
