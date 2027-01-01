package config

import (
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"time"

	"github.com/medzin/imap-mcp/internal/imap"
)

type Config struct {
	MCPAddr string
	IMAP    imap.Config
}

// Parser errors can include the entire input, including credentials.
type valueError struct {
	message string
	cause   error
}

func (e *valueError) Error() string {
	switch cause := e.cause.(type) {
	case *net.AddrError:
		return e.message + ": " + cause.Err
	case *os.PathError:
		return e.message + ": " + cause.Err.Error()
	}
	return e.message
}

func (e *valueError) Unwrap() error { return e.cause }

func Load() (Config, error) {
	cfg := Config{
		MCPAddr: os.Getenv("MCP_ADDR"),
		IMAP:    imap.Config{Addr: os.Getenv("IMAP_ADDR"), Timeout: 15 * time.Second},
	}
	if cfg.MCPAddr == "" {
		cfg.MCPAddr = "127.0.0.1:8080"
	}
	if _, _, err := net.SplitHostPort(cfg.MCPAddr); err != nil || strings.ContainsAny(cfg.MCPAddr, "/@") {
		return Config{}, &valueError{"MCP_ADDR must be host:port", err}
	}
	host, port, err := net.SplitHostPort(cfg.IMAP.Addr)
	if err != nil || host == "" || port == "" || strings.ContainsAny(cfg.IMAP.Addr, "/@") {
		return Config{}, &valueError{"IMAP_ADDR must be host:port", err}
	}
	for _, timeout := range []struct {
		key  string
		dest *time.Duration
	}{
		{"IMAP_TIMEOUT", &cfg.IMAP.Timeout},
		{"IMAP_IDLE_TIMEOUT", &cfg.IMAP.IdleTimeout},
	} {
		value := os.Getenv(timeout.key)
		if value == "" {
			continue
		}
		*timeout.dest, err = time.ParseDuration(value)
		if err != nil {
			return Config{}, &valueError{timeout.key + " must be a duration with a valid unit, e.g. 15s", err}
		}
		if *timeout.dest <= 0 {
			return Config{}, errors.New(timeout.key + " must be a positive duration")
		}
	}
	if os.Getenv("IMAP_CA_FILE") != "" {
		pem, err := readConfigFile("IMAP_CA_FILE")
		if err != nil {
			return Config{}, err
		}
		cfg.IMAP.Roots = x509.NewCertPool()
		if !cfg.IMAP.Roots.AppendCertsFromPEM(pem) {
			return Config{}, errors.New("IMAP_CA_FILE contains no certificates")
		}
	}
	cfg.IMAP.Username, err = credential("IMAP_USERNAME_FILE")
	if err != nil {
		return Config{}, err
	}
	cfg.IMAP.Password, err = credential("IMAP_PASSWORD_FILE")
	if err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func readConfigFile(key string) ([]byte, error) {
	path := os.Getenv(key)
	if path == "" {
		return nil, fmt.Errorf("%s is required", key)
	}
	data, err := os.ReadFile(path) // #nosec G304 G703 -- only the operator supplies configuration paths.
	if err != nil {
		return nil, &valueError{"cannot read " + key, err}
	}
	return data, nil
}

func credential(key string) (string, error) {
	data, err := readConfigFile(key)
	if err != nil {
		return "", err
	}
	value := strings.TrimRight(string(data), "\r\n")
	if value == "" {
		return "", fmt.Errorf("%s points to an empty file", key)
	}
	return value, nil
}
