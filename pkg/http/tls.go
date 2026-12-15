package http

import (
	"crypto/tls"
	"encoding/pem"
	"fmt"
	"net/http"
	"os"

	"needful-t.ee/expeditor/pkg/config"
)

// serverTLSConfig loads the TLS certificate and private key of the HTTP webhook from the configured files.
// It returns nil without an error when neither is configured, i.e. for a server without TLS.
func serverTLSConfig(cfg *config.Details) (*tls.Config, error) {
	certs, err := loadKeyPair(cfg.Webhook.TLSCertFile, cfg.Webhook.TLSKeyFile, "webhook")
	if err != nil {
		return nil, err
	}
	if certs == nil {
		return nil, nil //nolint:nilnil // No TLS is a valid configuration, not an error.
	}

	// When TLS is configured, we do not allow any version older than 1.3.
	return &tls.Config{Certificates: certs, MinVersion: tls.VersionTLS13}, nil
}

// loadKeyPair reads and parses a PEM-encoded certificate and its private key from the given paths. It returns
// nil without an error when both paths are empty. [CheckConfig] rejects a configuration with only one of them.
func loadKeyPair(certPath, keyPath, description string) ([]tls.Certificate, error) {
	if certPath == "" && keyPath == "" {
		return nil, nil
	}

	cert, err := loadPEMFile(certPath, description+" TLS certificate")
	if err != nil {
		return nil, err
	}
	key, err := loadPEMFile(keyPath, description+" TLS private key")
	if err != nil {
		return nil, err
	}

	c, err := tls.X509KeyPair(cert, key)
	if err != nil {
		return nil, fmt.Errorf("parsing error in %s TLS key pair: %w", description, err)
	}
	return []tls.Certificate{c}, nil
}

func loadPEMFile(path, description string) ([]byte, error) {
	data, err := os.ReadFile(path) //gosec:disable G304 // Modifiable by design.
	if err != nil {
		return nil, fmt.Errorf("failed to read %s file: %w", description, err)
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("%s file is empty: %s", description, path)
	}
	if block, _ := pem.Decode(data); block == nil {
		return nil, fmt.Errorf("failed to parse PEM block for %s from: %s", description, path)
	}
	return data, nil
}

// protocols returns the set of HTTP protocols that the HTTP webhook accepts. Nil means the defaults of
// [http.Server]: HTTP/1.1, and also HTTP/2 when TLS is configured. With h2c, the server also accepts
// HTTP/2 over cleartext TCP from clients that start with it ("prior knowledge", RFC 9113 section 3.3).
// It doesn't support upgrading an HTTP/1.1 connection (the "Upgrade: h2c" header), which is deprecated.
func protocols(cfg *config.Details) *http.Protocols {
	if !cfg.Webhook.H2C {
		return nil
	}
	p := new(http.Protocols)
	p.SetHTTP1(true)
	p.SetUnencryptedHTTP2(true)
	return p
}
