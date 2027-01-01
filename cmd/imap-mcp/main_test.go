package main

import (
	"net"
	"syscall"
	"testing"
)

func TestServerErrorDetail(t *testing.T) {
	for _, tt := range []struct{ addr, want string }{
		{"testuser:dummy-password", "unknown port in MCP_ADDR"},
		{"127.0.0.1:65536", "invalid port in MCP_ADDR"},
		{"bad host:8080", "MCP_ADDR host not found"},
	} {
		_, err := net.ResolveTCPAddr("tcp", tt.addr)
		if err == nil {
			t.Fatalf("expected resolution to fail for %q", tt.addr)
		}
		if got := serverErrorDetail(&net.OpError{Op: "listen", Err: err}); got != tt.want {
			t.Errorf("got %q, want %q", got, tt.want)
		}
	}
	if got := serverErrorDetail(&net.DNSError{Err: "private details", Name: "private host"}); got != "MCP_ADDR lookup failed" {
		t.Errorf("unexpected lookup diagnostic: %q", got)
	}
	if got := serverErrorDetail(&net.OpError{Op: "listen", Err: syscall.EADDRINUSE}); got != syscall.EADDRINUSE.Error() {
		t.Errorf("lost bind failure: %q", got)
	}
}
