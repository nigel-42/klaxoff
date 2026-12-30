package smtp

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"math/big"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nigel-42/klaxoff/internal/kind"
)

func TestSMTPSchemaDefaultsAndSecrets(t *testing.T) {
	k := &Kind{}
	if errs := kind.CompletenessErrors("smtp.settings", k.Settings(), k.DescribeSettings()); len(errs) > 0 {
		t.Fatal(errs)
	}
	schema, err := kind.SchemaOf(k.Settings(), k.DescribeSettings())
	if err != nil {
		t.Fatal(err)
	}
	defaults := map[string]any{}
	secret := false
	for _, field := range schema {
		if field.Default != nil {
			defaults[field.Name] = field.Default
		}
		if field.Name == "password" {
			secret = field.Secret
		}
	}
	if defaults["port"] != float64(587) && defaults["port"] != 587 {
		t.Fatalf("port default = %#v", defaults["port"])
	}
	if defaults["security"] != "starttls" {
		t.Fatalf("security default = %#v", defaults["security"])
	}
	if !secret {
		t.Fatal("password must be a secret")
	}
}

func TestSMTPConnectionModes(t *testing.T) {
	cert, pool := testCert(t)
	cases := []struct {
		name     string
		security string
		tls      bool
		starttls bool
	}{
		{name: "none", security: "none"},
		{name: "starttls", security: "starttls", starttls: true},
		{name: "tls", security: "tls", tls: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := startSMTP(t, smtpServerOpt{cert: cert, starttls: tc.starttls, implicitTLS: tc.tls, user: "mailer", pass: "secret"})
			k := boundKind(server, tc.security, pool)
			if err := k.verify(context.Background(), mustSettings(t, k)); err != nil {
				t.Fatal(err)
			}
			if server.messages() != 0 {
				t.Fatal("verify sent mail")
			}
		})
	}
}

func TestSMTPStartTLSRequiredAndAuthFailure(t *testing.T) {
	plain := startSMTP(t, smtpServerOpt{})
	k := boundKind(plain, "starttls", nil)
	if err := k.verify(context.Background(), mustSettings(t, k)); err == nil || !strings.Contains(err.Error(), "starttls") {
		t.Fatalf("starttls error = %v", err)
	}

	cert, pool := testCert(t)
	auth := startSMTP(t, smtpServerOpt{cert: cert, starttls: true, user: "mailer", pass: "secret"})
	bad := boundKind(auth, "starttls", pool)
	cfg := mustSettings(t, bad)
	cfg.Password = "wrong-password"
	err := bad.verify(context.Background(), cfg)
	if err == nil || strings.Contains(err.Error(), "wrong-password") || strings.Contains(err.Error(), "secret") {
		t.Fatalf("auth error = %v", err)
	}
}

func TestSMTPVerifyAction(t *testing.T) {
	server := startSMTP(t, smtpServerOpt{})
	k := boundKind(server, "none", nil)
	got := k.RunAction(context.Background(), "verify_connection", nil, nil)
	if !got.OK {
		t.Fatalf("verify = %#v", got)
	}
	if server.messages() != 0 {
		t.Fatal("verify sent mail")
	}
}

func boundKind(server *smtpServer, security string, pool *x509.CertPool) *Kind {
	k := &Kind{}
	if pool != nil {
		k.tlsConf = &tls.Config{RootCAs: pool, ServerName: "localhost"}
	}
	k.Bind(nil, func() (map[string]any, map[string]any, error) {
		return map[string]any{
			"host": server.host, "port": server.port, "security": security,
			"username": server.user, "from_address": "klaxoff@example.com",
		}, map[string]any{"password": server.pass}, nil
	})
	return k
}

func mustSettings(t *testing.T, k *Kind) kindSettings {
	t.Helper()
	cfg, err := k.current()
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

type smtpServerOpt struct {
	cert        tls.Certificate
	starttls    bool
	implicitTLS bool
	user        string
	pass        string
}

type smtpServer struct {
	host     string
	port     int
	user     string
	pass     string
	mu       sync.Mutex
	received []string
	ln       net.Listener
}

func (s *smtpServer) messages() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.received)
}

func startSMTP(t *testing.T, opt smtpServerOpt) *smtpServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if opt.implicitTLS {
		ln = tls.NewListener(ln, &tls.Config{Certificates: []tls.Certificate{opt.cert}})
	}
	host, portText, _ := net.SplitHostPort(ln.Addr().String())
	port := 0
	for _, c := range portText {
		port = port*10 + int(c-'0')
	}
	server := &smtpServer{host: host, port: port, user: opt.user, pass: opt.pass, ln: ln}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go server.serve(conn, opt)
		}
	}()
	return server
}

func (s *smtpServer) serve(conn net.Conn, opt smtpServerOpt) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	reader := bufio.NewReader(conn)
	write := func(line string) { _, _ = conn.Write([]byte(line + "\r\n")) }
	write("220 localhost ESMTP")
	authed := s.user == ""
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimSpace(line)
		upper := strings.ToUpper(line)
		switch {
		case strings.HasPrefix(upper, "EHLO"), strings.HasPrefix(upper, "HELO"):
			write("250-localhost")
			if opt.starttls {
				write("250-STARTTLS")
			}
			if s.user != "" {
				write("250-AUTH PLAIN")
			}
			write("250 OK")
		case upper == "STARTTLS":
			write("220 ready")
			tlsConn := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{opt.cert}})
			if err := tlsConn.Handshake(); err != nil {
				return
			}
			conn = tlsConn
			reader = bufio.NewReader(conn)
			write = func(line string) { _, _ = conn.Write([]byte(line + "\r\n")) }
		case strings.HasPrefix(upper, "AUTH"):
			if s.pass != "" && !strings.Contains(line, "ignore") {
				// PLAIN payload is base64; accept only the configured password by decoding loosely.
				if !plainAuthOK(line, s.user, s.pass) {
					write("535 authentication failed")
					continue
				}
			}
			write("235 ok")
			authed = true
		case strings.HasPrefix(upper, "MAIL"):
			if !authed {
				write("530 auth required")
				continue
			}
			write("250 ok")
		case strings.HasPrefix(upper, "RCPT"):
			write("250 ok")
		case upper == "DATA":
			write("354 go")
			var body strings.Builder
			for {
				part, err := reader.ReadString('\n')
				if err != nil {
					return
				}
				if strings.TrimSpace(part) == "." {
					break
				}
				body.WriteString(part)
			}
			s.mu.Lock()
			s.received = append(s.received, body.String())
			s.mu.Unlock()
			write("250 ok")
		case upper == "QUIT":
			write("221 bye")
			return
		default:
			write("250 ok")
		}
	}
}

func plainAuthOK(line, user, pass string) bool {
	parts := strings.Fields(line)
	if len(parts) < 3 {
		return false
	}
	raw, err := base64.StdEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	fields := strings.Split(string(raw), "\x00")
	return len(fields) == 3 && fields[1] == user && fields[2] == pass
}

func testCert(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "localhost"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		DNSNames:     []string{"localhost"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool.AddCert(parsed)
	return cert, pool
}
