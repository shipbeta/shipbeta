// Package config reads server settings from environment variables.
package config

import (
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/shipbeta/shipbeta/internal/mail"
)

// AppName is the product name in lowercase.
const AppName = "shipbeta"

type Config struct {
	Addr           string
	PublicURL      string // no trailing slash
	DatabaseURL    string
	SecretKey      []byte
	AdminToken     string
	MaxUploadBytes int64
	TempDir        string
	ClientIPHeader string // set by a trusted proxy, such as X-Forwarded-For

	StorageDriver string // "local" or "s3"
	StoragePath   string
	S3            S3

	Mail mail.Config
	// PEM files that sign the profile for registering an iPhone. Optional.
	ProfileCert, ProfileKey string
	SourceURL               string // where users of this server find its source code
	// DeviceCA replaces Apple's certificate in tests. It can't be set from outside.
	DeviceCA *x509.Certificate
}

type S3 struct {
	Endpoint     string // empty means AWS
	Region       string
	Bucket       string
	AccessKey    string
	SecretKey    string
	UsePathStyle bool
}

func Load() (Config, error) { return load(os.Getenv) }

func load(getenv func(string) string) (Config, error) {
	get := func(key, fallback string) string {
		if v := strings.TrimSpace(getenv("SHIPBETA_" + key)); v != "" {
			return v
		}
		return fallback
	}
	c := Config{
		Addr:           get("ADDR", ":8090"),
		PublicURL:      strings.TrimRight(get("PUBLIC_URL", "http://localhost:8090"), "/"),
		DatabaseURL:    get("DATABASE_URL", ""),
		SecretKey:      []byte(get("SECRET_KEY", "")),
		AdminToken:     get("ADMIN_TOKEN", ""),
		TempDir:        get("TEMP_DIR", os.TempDir()),
		ClientIPHeader: get("CLIENT_IP_HEADER", ""),
		StorageDriver:  get("STORAGE", "local"),
		ProfileCert:    get("PROFILE_CERT", ""),
		ProfileKey:     get("PROFILE_KEY", ""),
		SourceURL:      get("SOURCE_URL", "https://github.com/shipbeta/shipbeta"),
		StoragePath:    get("STORAGE_PATH", "./data"),
		S3: S3{
			Endpoint:     get("S3_ENDPOINT", ""),
			Region:       get("S3_REGION", "auto"),
			Bucket:       get("S3_BUCKET", ""),
			AccessKey:    get("S3_ACCESS_KEY", ""),
			SecretKey:    get("S3_SECRET_KEY", ""),
			UsePathStyle: get("S3_PATH_STYLE", "true") == "true",
		},
	}

	var errs []error
	mb, err := strconv.ParseInt(get("MAX_UPLOAD_MB", "2048"), 10, 64)
	if err != nil || mb <= 0 || mb > 1<<20 {
		errs = append(errs, errors.New("SHIPBETA_MAX_UPLOAD_MB must be between 1 and 1048576"))
	}
	c.MaxUploadBytes = mb << 20

	if u, err := url.Parse(c.PublicURL); err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		errs = append(errs, fmt.Errorf("SHIPBETA_PUBLIC_URL is not a valid http(s) URL: %q", c.PublicURL))
	}
	if c.DatabaseURL == "" {
		errs = append(errs, errors.New("SHIPBETA_DATABASE_URL is required"))
	}
	if len(c.SecretKey) < 32 {
		errs = append(errs, errors.New("SHIPBETA_SECRET_KEY must be at least 32 characters (try: openssl rand -hex 32)"))
	}
	c.Mail = mail.Config{Host: get("SMTP_HOST", ""), User: get("SMTP_USER", ""), Password: get("SMTP_PASSWORD", ""),
		From: get("SMTP_FROM", ""), Insecure: get("SMTP_INSECURE", "") == "true"}
	if c.Mail.Enabled() {
		if c.Mail.Port, err = strconv.Atoi(get("SMTP_PORT", "587")); err != nil || c.Mail.Port < 1 || c.Mail.Port > 65535 {
			errs = append(errs, errors.New("SHIPBETA_SMTP_PORT must be a port number, usually 587 or 465"))
		}
		if u, err := url.Parse(c.PublicURL); err == nil && strings.Contains(u.Hostname(), ".") && net.ParseIP(u.Hostname()) == nil {
			c.Mail.Name = u.Hostname()
		}
		if _, _, err := mail.ParseAddress(c.Mail.From); err != nil {
			errs = append(errs, errors.New("SHIPBETA_SMTP_FROM must be the address emails come from, such as ShipBeta <builds@example.com>"))
		}
	}
	if (c.ProfileCert == "") != (c.ProfileKey == "") {
		errs = append(errs, errors.New("set both SHIPBETA_PROFILE_CERT and SHIPBETA_PROFILE_KEY, or neither"))
	}
	if u, err := url.Parse(c.SourceURL); err != nil || u.Host == "" || u.Scheme != "https" && u.Scheme != "http" {
		errs = append(errs, fmt.Errorf("SHIPBETA_SOURCE_URL is not a valid URL: %q", c.SourceURL))
	}
	if len(c.AdminToken) < 24 {
		errs = append(errs, errors.New("SHIPBETA_ADMIN_TOKEN must be at least 24 characters (try: openssl rand -hex 24)"))
	}
	switch c.StorageDriver {
	case "local":
	case "s3":
		if c.S3.Bucket == "" || c.S3.AccessKey == "" || c.S3.SecretKey == "" {
			errs = append(errs, errors.New("S3 storage needs SHIPBETA_S3_BUCKET, SHIPBETA_S3_ACCESS_KEY and SHIPBETA_S3_SECRET_KEY"))
		}
	default:
		errs = append(errs, fmt.Errorf("SHIPBETA_STORAGE must be \"local\" or \"s3\", got %q", c.StorageDriver))
	}
	return c, errors.Join(errs...)
}

// SupportsIOS reports whether iPhones can install from PublicURL. iOS only
// loads install manifests over HTTPS.
func (c Config) SupportsIOS() bool { return strings.HasPrefix(c.PublicURL, "https://") }

// UploadOrigin is where browsers send files when it isn't this server.
func (c Config) UploadOrigin() string {
	if c.StorageDriver != "s3" {
		return ""
	}
	if c.S3.Endpoint == "" {
		if c.S3.UsePathStyle {
			return "https://s3." + c.S3.Region + ".amazonaws.com"
		}
		return "https://" + c.S3.Bucket + ".s3." + c.S3.Region + ".amazonaws.com"
	}
	u, err := url.Parse(c.S3.Endpoint)
	if err != nil {
		return ""
	}
	if !c.S3.UsePathStyle {
		u.Host = c.S3.Bucket + "." + u.Host
	}
	return u.Scheme + "://" + u.Host
}
