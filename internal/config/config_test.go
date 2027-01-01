package config

import (
	"errors"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInvalidAddressRedactsCredentials(t *testing.T) {
	t.Setenv("MCP_ADDR", "")
	t.Setenv("IMAP_ADDR", "mail.example.org:993")
	for _, key := range []string{"IMAP_ADDR", "MCP_ADDR"} {
		t.Run(key, func(t *testing.T) {
			const addr = "imaps://testuser:dummy-password@mail.example.org:993"
			t.Setenv(key, addr)
			_, err := Load()
			if cause, ok := errors.AsType[*net.AddrError](err); !ok || cause.Addr != addr {
				t.Fatal("expected the original address error")
			}
			var logs strings.Builder
			slog.New(slog.NewTextHandler(&logs, nil)).Error("Failed to load configuration", "error", err)
			line := logs.String()
			if !strings.Contains(line, key) || strings.Contains(line, "testuser") || strings.Contains(line, "dummy-password") {
				t.Fatalf("log must identify %s without exposing credentials", key)
			}
		})
	}
}

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	user := filepath.Join(dir, "username")
	password := filepath.Join(dir, "password")
	if err := os.WriteFile(user, []byte("tester\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(password, []byte(" pass word \r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MCP_ADDR", "")
	t.Setenv("IMAP_ADDR", "mail.example.org:993")
	t.Setenv("IMAP_USERNAME_FILE", user)
	t.Setenv("IMAP_PASSWORD_FILE", password)
	t.Setenv("IMAP_CA_FILE", "")
	t.Setenv("IMAP_TIMEOUT", "3s")
	t.Setenv("IMAP_IDLE_TIMEOUT", "2m")

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MCPAddr != "127.0.0.1:8080" {
		t.Errorf("unexpected default MCP address %q", cfg.MCPAddr)
	}
	if cfg.IMAP.Username != "tester" || cfg.IMAP.Password != " pass word " || cfg.IMAP.Timeout != 3*time.Second || cfg.IMAP.IdleTimeout != 2*time.Minute {
		t.Error("unexpected credentials or timeout")
	}
	for _, tt := range []struct {
		name, key, value, hint string
		wrapped                bool
	}{
		{"missing port", "IMAP_ADDR", "mail.example.org", "host:port", true},
		{"empty host", "IMAP_ADDR", ":993", "host:port", false},
		{"missing unit", "IMAP_TIMEOUT", "2", "15s", true},
		{"unknown unit", "IMAP_TIMEOUT", "2x", "15s", true},
		{"zero timeout", "IMAP_TIMEOUT", "0s", "positive", false},
		{"negative timeout", "IMAP_TIMEOUT", "-1s", "positive", false},
		{"invalid idle timeout", "IMAP_IDLE_TIMEOUT", "private", "valid unit", true},
		{"zero idle timeout", "IMAP_IDLE_TIMEOUT", "0s", "positive", false},
		{"missing username", "IMAP_USERNAME_FILE", "", "required", false},
		{"missing password file", "IMAP_PASSWORD_FILE", filepath.Join(dir, "missing"), "cannot read", true},
		{"invalid certificate", "IMAP_CA_FILE", user, "no certificates", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(tt.key, tt.value)
			_, err := Load()
			if err == nil || !strings.Contains(err.Error(), tt.key) || !strings.Contains(err.Error(), tt.hint) {
				t.Fatalf("expected %s error with %q, got %v", tt.key, tt.hint, err)
			}
			if (errors.Unwrap(err) != nil) != tt.wrapped {
				t.Errorf("expected wrapped cause = %t, got %v", tt.wrapped, err)
			}
		})
	}
}
