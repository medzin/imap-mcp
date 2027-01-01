package imap

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"testing"

	"github.com/emersion/go-imap/v2"
)

func TestClassify(t *testing.T) {
	hostErr := x509.HostnameError{Certificate: &x509.Certificate{}, Host: "private"}
	unavailable := &imap.Error{Type: imap.StatusResponseTypeNo, Code: "unavailable"}
	missing := &imap.Error{Type: imap.StatusResponseTypeNo, Code: "nonexistent"}
	for _, tt := range []struct {
		name string
		err  error
		want Failure
	}{
		{"authentication", ErrAuthentication, Failure{ErrAuthentication, "LOGIN", "authentication", ""}},
		{"login unavailable", loginError(unavailable), Failure{ErrUnavailable, "LOGIN", "unavailable", ""}},
		{"list unavailable", ErrListFolders.wrap(unavailable), Failure{ErrUnavailable, "LIST", "unavailable", ""}},
		{"status unavailable", ErrFolderStatus.wrap(unavailable), Failure{ErrUnavailable, "STATUS", "unavailable", ""}},
		{"status missing", ErrFolderStatus.wrap(missing), Failure{ErrFolderUnavailable, "STATUS", "folder_unavailable", ""}},
		{"examine missing", ErrExamine.wrap(missing), Failure{ErrFolderUnavailable, "EXAMINE", "folder_unavailable", ""}},
		{"disabled", ErrLoginDisabled, Failure{ErrLoginDisabled, "LOGIN", "login_disabled", ""}},
		{"protocol", ErrLogin, Failure{ErrLogin, "LOGIN", "login", ""}},
		{"greeting", ErrGreeting, Failure{ErrGreeting, "greeting", "greeting", ""}},
		{"capability", ErrCapability, Failure{ErrCapability, "CAPABILITY", "capability", ""}},
		{"list", ErrListFolders, Failure{ErrListFolders, "LIST", "list_folders", ""}},
		{"status", ErrFolderStatus.wrap(errors.New("private")), Failure{ErrFolderStatus, "STATUS", "get_folder_status", ""}},
		{"status disconnect", ErrFolderStatus.wrap(io.EOF), Failure{ErrConnection, "STATUS", "connection", "unexpected_eof"}},
		{"unknown authority", ErrTLSCertificate.wrap(x509.UnknownAuthorityError{}),
			Failure{ErrTLSCertificate, "tls", "tls_certificate", "unknown_authority"}},
		{"wrong host", ErrTLSCertificate.wrap(hostErr),
			Failure{ErrTLSCertificate, "tls", "tls_certificate", "hostname_mismatch"}},
		{"DNS", ErrConnection.wrap(&net.DNSError{Name: "private"}),
			Failure{ErrConnection, "dial", "connection", "dns"}},
		{"disconnect", loginError(io.ErrUnexpectedEOF), Failure{ErrConnection, "LOGIN", "connection", "unexpected_eof"}},
		{"list disconnect", ErrListFolders.wrap(io.EOF), Failure{ErrConnection, "LIST", "connection", "unexpected_eof"}},
		{"capability disconnect", ErrCapability.wrap(net.ErrClosed), Failure{ErrConnection, "CAPABILITY", "connection", ""}},
		{"login invalid reply", loginError(errors.New("invalid response")), Failure{ErrLogin, "LOGIN", "login", ""}},
		{"canceled list", fmt.Errorf("%w: %w", context.Canceled, ErrListFolders.wrap(io.ErrClosedPipe)),
			Failure{context.Canceled, "request", "canceled", ""}},
		{"timeout", fmt.Errorf("%w: %w", context.DeadlineExceeded, ErrGreeting),
			Failure{context.DeadlineExceeded, "request", "timeout", ""}},
		{"canceled", fmt.Errorf("%w: %w", context.Canceled, ErrConnection),
			Failure{context.Canceled, "request", "canceled", ""}},
		{"unknown", errors.New("private"), Failure{nil, "unknown", "unknown", ""}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := Classify(fmt.Errorf("private response: %w", tt.err)); got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestListConnectionErrorPreservesCause(t *testing.T) {
	cause := &net.OpError{Op: "read", Net: "tcp", Err: errors.New("connection reset")}
	err := ErrListFolders.wrap(cause)
	if !errors.Is(err, ErrConnection) || !errors.Is(err, ErrListFolders) {
		t.Fatalf("expected both connection and LIST errors, got %v", err)
	}
	if got, ok := errors.AsType[*net.OpError](err); !ok || got != cause {
		t.Fatalf("expected original network error, got %v", got)
	}
}
