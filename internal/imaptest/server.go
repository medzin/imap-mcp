// Package imaptest runs disposable Dovecot servers for IMAP integration tests.
//
// Use [NewServer] to test with LIST-STATUS and [NewBasicServer] to test
// without it. Both constructors skip the test in short mode. Otherwise,
// they start a Docker container and remove it when the test ends.
//
// [Server.Config] provides the address, credentials, and trusted TLS roots.
package imaptest

import (
	"context"
	"crypto/rand"
	"crypto/x509"
	"io"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/exec"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/medzin/imap-mcp/internal/imap"
)

const dovecotImage = "dovecot/dovecot:2.4.2@sha256:3fe299453447826694a42f7bb04b8ea12bc36bbc353fac154df05a0e7d6eaf48"
const containerTimeout = 10 * time.Second

type Server struct {
	container *testcontainers.DockerContainer
	cfg       imap.Config
}

// NewServer starts Dovecot with its default capabilities.
func NewServer(t testing.TB) *Server {
	t.Helper()
	return newServer(t, false)
}

// NewBasicServer starts Dovecot with only IMAP4rev1 advertised.
func NewBasicServer(t testing.TB) *Server {
	t.Helper()
	return newServer(t, true)
}

func newServer(t testing.TB, basic bool) *Server {
	t.Helper()
	if testing.Short() {
		t.Skip("IMAP integration tests require Docker")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()

	const imaps = "31993/tcp"
	opts := []testcontainers.ContainerCustomizer{
		testcontainers.WithExposedPorts(imaps),
		testcontainers.WithHostConfigModifier(func(cfg *container.HostConfig) {
			cfg.PortBindings = network.PortMap{
				network.MustParsePort(imaps): {{HostIP: netip.MustParseAddr("127.0.0.1")}},
			}
		}),
		testcontainers.WithWaitStrategy(
			wait.ForExec([]string{"doveadm", "service", "status", "imap-login"}),
			wait.ForListeningPort(imaps).SkipInternalCheck(),
		),
	}
	if basic {
		opts = append(opts, testcontainers.WithFiles(testcontainers.ContainerFile{
			Reader:            strings.NewReader("imap_capability = IMAP4rev1\n"),
			ContainerFilePath: "/etc/dovecot/conf.d/test.conf",
			FileMode:          0644,
		}))
	}
	server, err := testcontainers.Run(ctx, dovecotImage, opts...)
	testcontainers.CleanupContainer(t, server)
	if err != nil {
		t.Fatal(err)
	}
	port, err := server.MappedPort(ctx, imaps)
	if err != nil {
		t.Fatal(err)
	}

	s := &Server{container: server, cfg: imap.Config{
		Addr:     net.JoinHostPort("localhost", port.Port()),
		Username: "tester",
		Password: "supersecret",
		Timeout:  10 * time.Second,
		Roots:    x509.NewCertPool(),
	}}
	cert := s.exec(t, "read TLS certificate", "openssl", "x509", "-in", "/etc/dovecot/ssl/tls.crt")
	if !s.cfg.Roots.AppendCertsFromPEM([]byte(cert)) {
		t.Fatal("invalid Dovecot TLS certificate")
	}
	return s
}

func (s *Server) Config() imap.Config {
	cfg := s.cfg
	cfg.Roots = cfg.Roots.Clone()
	return cfg
}

func (s *Server) CreateFolder(t testing.TB, name string) {
	t.Helper()
	s.exec(t, "create mailbox", "doveadm", "mailbox", "create", "-u", s.cfg.Username, name)
}

func (s *Server) RenameFolder(t testing.TB, from, to string) {
	t.Helper()
	s.exec(t, "rename mailbox", "doveadm", "mailbox", "rename", "-u", s.cfg.Username, from, to)
}

type Message struct {
	Raw   string
	Flags string
}

func (s *Server) AddMessage(t testing.TB, folder string, msg Message) {
	t.Helper()
	guid := rand.Text()
	path := "/tmp/" + guid + ".eml"
	ctx, cancel := context.WithTimeout(t.Context(), containerTimeout)
	defer cancel()
	// Docker copies as root, while doveadm runs as vmail in this disposable container.
	if err := s.container.CopyToContainer(ctx, []byte(msg.Raw), path, 0444); err != nil {
		t.Fatalf("upload message: %v", err)
	}
	s.exec(t, "doveadm save", "sh", "-ec", `doveadm save -u "$1" -m "$2" -g "$3" < "$4"`,
		"sh", s.cfg.Username, folder, guid, path)
	if msg.Flags != "" {
		s.exec(t, "add message flags", "doveadm", "flags", "add", "-u", s.cfg.Username, msg.Flags, "guid", guid)
	}
}

type CommandStats struct {
	Total      int
	Successful int
}

func (s *Server) Commands(t testing.TB) map[string]CommandStats {
	t.Helper()
	stats := make(map[string]CommandStats)
	for line := range strings.SplitSeq(s.exec(t, "read command stats", "doveadm", "stats", "dump"), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 || fields[1] != "duration" {
			continue
		}
		command, ok := strings.CutPrefix(fields[0], "imap_command_")
		if !ok {
			continue
		}
		count, err := strconv.Atoi(fields[2])
		if err != nil {
			t.Fatal(err)
		}
		command = strings.Replace(command, "UID_", "UID ", 1)
		name, status, _ := strings.Cut(command, "_")
		entry := stats[name]
		switch status {
		case "":
			entry.Total = count
		case "OK":
			entry.Successful = count
		}
		stats[name] = entry
	}
	return stats
}

func (s *Server) exec(t testing.TB, operation string, command ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), containerTimeout)
	defer cancel()
	code, reader, err := s.container.Exec(ctx, command, exec.Multiplexed())
	if err != nil {
		t.Fatalf("%s: %v", operation, err)
	}
	if code != 0 {
		t.Fatalf("%s exited with %d", operation, code)
	}
	output, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("%s: %v", operation, err)
	}
	return string(output)
}
