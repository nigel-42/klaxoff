// Package smtp is the compiled-in SMTP effluent kind.
package smtp

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/mail"
	"net/smtp"
	"strings"
	"time"

	"github.com/nigel-42/klaxoff/internal/kind"
	"github.com/nigel-42/klaxoff/internal/kinds/shared"
	"github.com/nigel-42/klaxoff/internal/storage"
)

func init() {
	kind.Register(&Kind{})
}

// Kind sends deliveries through one SMTP server.
type Kind struct {
	settings func() (kindSettings, error)
	tlsConf  *tls.Config
	db       storage.Storage
}

type kindSettings struct {
	Host        string `json:"host" required:"true"`
	Port        int    `json:"port" default:"587" min:"1" max:"65535"`
	Security    string `json:"security" default:"starttls" enum:"starttls|STARTTLS,tls|TLS,none|None"`
	Username    string `json:"username"`
	Password    string `json:"password" secret:"true"`
	FromAddress string `json:"from_address" required:"true" format:"email"`
	FromName    string `json:"from_name"`
}

func (kindSettings) Describe() map[string]kind.FieldDesc {
	return map[string]kind.FieldDesc{
		"host":         {Label: "Host"},
		"port":         {Label: "Port"},
		"security":     {Label: "Security", Help: "starttls upgrades the connection, tls uses implicit TLS, none sends in the clear"},
		"username":     {Label: "Username"},
		"password":     {Label: "Password"},
		"from_address": {Label: "From address"},
		"from_name":    {Label: "From name"},
	}
}

func (k *Kind) Name() string         { return "smtp" }
func (k *Kind) Label() string        { return "SMTP" }
func (k *Kind) Description() string  { return "Send deliveries as email" }
func (k *Kind) Directions() []string { return []string{kind.DirectionEffluent} }
func (k *Kind) RowTypes() []string   { return []string{kind.RowTarget} }
func (k *Kind) Settings() any        { return &kindSettings{} }
func (k *Kind) Row(string) any       { return &targetSettings{} }
func (k *Kind) DescribeSettings() map[string]kind.FieldDesc {
	return kindSettings{}.Describe()
}
func (k *Kind) DescribeRow(string) map[string]kind.FieldDesc {
	return targetSettings{}.Describe()
}
func (k *Kind) ValidateSettings(settings any) []kind.FieldError {
	cfg, _ := settings.(*kindSettings)
	if cfg == nil {
		return nil
	}
	if strings.ContainsAny(cfg.Host, "\r\n") || strings.ContainsAny(cfg.FromName, "\r\n") {
		return []kind.FieldError{{Field: "host", Message: "must not contain line breaks"}}
	}
	return nil
}
func (k *Kind) ValidateRow(_ string, settings any) []kind.FieldError {
	row, _ := settings.(*targetSettings)
	return validateTarget(row)
}
func (k *Kind) HasWorker() bool { return false }
func (k *Kind) Actions() []kind.Action {
	return []kind.Action{
		{Name: "verify_connection", Label: "Verify connection", Scope: kind.ScopeKind},
		{Name: "send_test", Label: "Send test", Scope: kind.ScopeItem},
	}
}

// Bind records the settings lookup used by this kind.
func (k *Kind) Bind(store storage.Storage, settings func() (map[string]any, map[string]any, error)) {
	k.db = store
	k.settings = func() (kindSettings, error) {
		plain, secrets, err := settings()
		if err != nil {
			return kindSettings{}, err
		}
		cfg := kindSettings{}
		_ = kind.DecodeMap(&cfg, shared.MergeMaps(plain, secrets))
		if cfg.Port == 0 {
			cfg.Port = 587
		}
		if cfg.Security == "" {
			cfg.Security = "starttls"
		}
		return cfg, nil
	}
}

func (k *Kind) current() (kindSettings, error) {
	if k.settings == nil {
		return kindSettings{}, fmt.Errorf("smtp settings unavailable")
	}
	return k.settings()
}

func (k *Kind) RunAction(ctx context.Context, name string, row *kind.Row, input map[string]any) kind.ActionResult {
	if name == "send_test" {
		if row == nil {
			return kind.ActionResult{Message: "item action requires a target"}
		}
		if err := k.sendTest(ctx, *row); err != nil {
			return kind.ActionResult{Message: publicSMTPError(err)}
		}
		return kind.ActionResult{OK: true, Message: "test sent"}
	}
	if name != "verify_connection" {
		return kind.ActionResult{Message: "unknown action"}
	}
	cfg, err := k.current()
	if err != nil {
		return kind.ActionResult{Message: err.Error()}
	}
	if err := k.verify(ctx, cfg); err != nil {
		return kind.ActionResult{Message: publicSMTPError(err)}
	}
	return kind.ActionResult{OK: true, Message: "smtp connection verified"}
}

func (k *Kind) verify(ctx context.Context, cfg kindSettings) error {
	client, err := k.connect(ctx, cfg)
	if err != nil {
		return err
	}
	defer client.Close()
	return client.Quit()
}

func (k *Kind) connect(ctx context.Context, cfg kindSettings) (*smtp.Client, error) {
	addr := net.JoinHostPort(cfg.Host, fmt.Sprintf("%d", cfg.Port))
	dialer := net.Dialer{Timeout: 10 * time.Second}
	var conn net.Conn
	var err error
	switch cfg.Security {
	case "tls":
		conn, err = tls.DialWithDialer(&dialer, "tcp", addr, k.tlsConfig(cfg.Host))
	default:
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return nil, fmt.Errorf("smtp connect failed")
	}
	client, err := smtp.NewClient(conn, cfg.Host)
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("smtp handshake failed")
	}
	if cfg.Security == "starttls" {
		ok, _ := client.Extension("STARTTLS")
		if !ok {
			_ = client.Close()
			return nil, fmt.Errorf("smtp starttls required")
		}
		if err := client.StartTLS(k.tlsConfig(cfg.Host)); err != nil {
			_ = client.Close()
			return nil, fmt.Errorf("smtp starttls failed")
		}
	}
	if cfg.Username != "" {
		auth := smtp.PlainAuth("", cfg.Username, cfg.Password, cfg.Host)
		if err := client.Auth(auth); err != nil {
			_ = client.Close()
			return nil, fmt.Errorf("smtp authentication failed")
		}
	}
	return client, nil
}

func (k *Kind) tlsConfig(host string) *tls.Config {
	if k.tlsConf != nil {
		cfg := k.tlsConf.Clone()
		if cfg.ServerName == "" {
			cfg.ServerName = host
		}
		return cfg
	}
	return &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
}

func publicSMTPError(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func validEmail(value string) bool {
	if strings.ContainsAny(value, "\r\n") {
		return false
	}
	_, err := mail.ParseAddress(value)
	return err == nil
}
