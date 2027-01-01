package imaptest

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/medzin/imap-mcp/internal/imap"
)

// NewScriptedServer returns a client configuration and a function that accepts
// each TLS connection so the test can control individual IMAP replies.
func NewScriptedServer(t *testing.T) (imap.Config, func() *tls.Conn) {
	t.Helper()
	cert := httptest.NewTLSServer(nil)
	cert.Close()
	roots := x509.NewCertPool()
	roots.AddCert(cert.Certificate())
	listener, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	deadline := time.Now().Add(5 * time.Second)
	if err := listener.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	cfg := imap.Config{
		Addr: listener.Addr().String(), Roots: roots, Timeout: 10 * time.Second,
		Username: "tester", Password: "dummy",
	}
	return cfg, func() *tls.Conn {
		t.Helper()
		raw, err := listener.Accept()
		if err != nil {
			t.Fatal(err)
		}
		conn := tls.Server(raw, cert.TLS)
		t.Cleanup(func() { _ = conn.Close() })
		if err := conn.SetDeadline(deadline); err != nil {
			t.Fatal(err)
		}
		return conn
	}
}

// ReadCommand reads the tag and command from a single IMAP command line.
func ReadCommand(t *testing.T, r *bufio.Reader) (tag, command string) {
	t.Helper()
	line, err := r.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	tag, command, ok := strings.Cut(strings.TrimSuffix(line, "\r\n"), " ")
	if !ok || tag == "" || command == "" {
		t.Fatal("expected a tagged IMAP command")
	}
	return tag, command
}
