package imap

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"

	"github.com/emersion/go-imap/v2"
)

type Kind struct {
	operation, category, message string
}

func (k *Kind) Error() string { return "imap: " + k.message }

var (
	ErrConnection     = &Kind{"dial", "connection", "connection failed"}
	ErrTLSCertificate = &Kind{"tls", "tls_certificate", "certificate verification failed"}
	ErrGreeting       = &Kind{"greeting", "greeting", "greeting failed"}
	ErrCapability     = &Kind{"CAPABILITY", "capability", "capability discovery failed"}
	ErrEnable         = &Kind{"ENABLE", "capability", "capability negotiation failed"}
	ErrLoginDisabled  = &Kind{"LOGIN", "login_disabled", "LOGIN disabled"}
	ErrAuthentication = &Kind{"LOGIN", "authentication", "authentication failed"}
	ErrUnavailable    = &Kind{"unknown", "unavailable", "service unavailable"}
	ErrLogin          = &Kind{"LOGIN", "login", "LOGIN failed"}
	ErrListFolders    = &Kind{"LIST", "list_folders", "LIST failed"}

	ErrInvalidFolder     = &Kind{"STATUS", "invalid_folder", "invalid folder name"}
	ErrFolderUnavailable = &Kind{"STATUS", "folder_unavailable", "folder does not exist or is not selectable"}
	ErrFolderStatus      = &Kind{"STATUS", "get_folder_status", "STATUS failed"}

	ErrInvalidSearch = &Kind{"UID SEARCH", "invalid_search", "invalid search filter"}
	ErrInvalidDates  = &Kind{"UID SEARCH", "invalid_dates", "invalid date range"}
	ErrInvalidPage   = &Kind{"UID SEARCH", "invalid_page", "invalid search page"}
	ErrExamine       = &Kind{"EXAMINE", "examine", "EXAMINE failed"}
	ErrFolderChanged = &Kind{"EXAMINE", "folder_changed", "folder UIDVALIDITY changed"}
	ErrSearch        = &Kind{"UID SEARCH", "search_messages", "UID SEARCH failed"}
	ErrFetch         = &Kind{"UID FETCH", "fetch_messages", "UID FETCH failed"}
)

func (k *Kind) wrap(cause error) error {
	_, network := errors.AsType[*net.OpError](cause)
	disconnected := network || errors.Is(cause, net.ErrClosed) || errors.Is(cause, io.ErrClosedPipe) ||
		errors.Is(cause, io.EOF) || errors.Is(cause, io.ErrUnexpectedEOF)
	if disconnected && k != ErrConnection {
		return fmt.Errorf("%w: %w: %w", k, ErrConnection, cause)
	}
	if resp, ok := errors.AsType[*imap.Error](cause); ok && resp.Type == imap.StatusResponseTypeNo {
		switch imap.ResponseCode(strings.ToUpper(string(resp.Code))) {
		case imap.ResponseCodeUnavailable:
			return fmt.Errorf("%w: %w: %w", k, ErrUnavailable, cause)
		case imap.ResponseCodeNonExistent:
			if k == ErrFolderStatus || k == ErrExamine {
				return fmt.Errorf("%w: %w: %w", k, ErrFolderUnavailable, cause)
			}
		}
	}
	return fmt.Errorf("%w: %w", k, cause)
}

func loginError(err error) error {
	kind := ErrLogin
	resp, ok := errors.AsType[*imap.Error](err)
	if ok && resp.Type == imap.StatusResponseTypeNo {
		switch imap.ResponseCode(strings.ToUpper(string(resp.Code))) {
		case "", imap.ResponseCodeAuthenticationFailed, imap.ResponseCodeAuthorizationFailed, imap.ResponseCodeExpired:
			kind = ErrAuthentication
		}
	}
	return kind.wrap(err)
}

// Failure contains a known error category and safe diagnostic fields.
// Kind is a sentinel error, or nil for an unrecognized failure.
type Failure struct {
	Kind      error
	Operation string
	Category  string
	Detail    string
}

func Classify(err error) Failure {
	detail := errorDetail(err)
	if errors.Is(err, context.Canceled) {
		return Failure{context.Canceled, "request", "canceled", detail}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return Failure{context.DeadlineExceeded, "request", "timeout", detail}
	}
	kind, ok := errors.AsType[*Kind](err)
	if !ok {
		return Failure{nil, "unknown", "unknown", detail}
	}
	operation := kind.operation
	if errors.Is(err, ErrConnection) {
		kind = ErrConnection
	} else if errors.Is(err, ErrUnavailable) {
		kind = ErrUnavailable
	} else if errors.Is(err, ErrFolderUnavailable) {
		kind = ErrFolderUnavailable
	}
	return Failure{kind, operation, kind.category, detail}
}

func errorDetail(err error) string {
	if _, ok := errors.AsType[x509.UnknownAuthorityError](err); ok {
		return "unknown_authority"
	}
	if _, ok := errors.AsType[x509.HostnameError](err); ok {
		return "hostname_mismatch"
	}
	if _, ok := errors.AsType[*net.DNSError](err); ok {
		return "dns"
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return "unexpected_eof"
	}
	return ""
}
