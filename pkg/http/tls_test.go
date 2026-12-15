package http

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"

	"needful-t.ee/expeditor/pkg/config"
)

func TestServerTLSConfig(t *testing.T) {
	t.Parallel()

	cert, _ := testCertificate(t)
	certFile, keyFile := writeKeyPair(t, &cert)
	dir := t.TempDir()

	otherKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	otherKeyFile := filepath.Join(dir, "other.key")
	writeFile(t, otherKeyFile, privateKeyPEM(t, otherKey))

	emptyFile := filepath.Join(dir, "empty.pem")
	writeFile(t, emptyFile, nil)
	notPEMFile := filepath.Join(dir, "not.pem")
	writeFile(t, notPEMFile, []byte("NOT PEM"))
	missingFile := filepath.Join(dir, "missing.pem")

	tests := []struct {
		name    string
		cert    string
		key     string
		wantNil bool
		wantErr bool
	}{
		{
			name:    "no_tls",
			wantNil: true,
		},
		{
			name: "valid_key_pair",
			cert: certFile,
			key:  keyFile,
		},
		{
			name:    "cert_not_found",
			cert:    missingFile,
			key:     keyFile,
			wantErr: true,
		},
		{
			name:    "key_not_found",
			cert:    certFile,
			key:     missingFile,
			wantErr: true,
		},
		{
			name:    "cert_is_a_directory",
			cert:    dir,
			key:     keyFile,
			wantErr: true,
		},
		{
			name:    "cert_empty",
			cert:    emptyFile,
			key:     keyFile,
			wantErr: true,
		},
		{
			name:    "key_empty",
			cert:    certFile,
			key:     emptyFile,
			wantErr: true,
		},
		{
			name:    "cert_not_pem",
			cert:    notPEMFile,
			key:     keyFile,
			wantErr: true,
		},
		{
			name:    "key_not_pem",
			cert:    certFile,
			key:     notPEMFile,
			wantErr: true,
		},
		{
			name:    "mismatched_key",
			cert:    certFile,
			key:     otherKeyFile,
			wantErr: true,
		},
		{
			name:    "swapped_files",
			cert:    keyFile,
			key:     certFile,
			wantErr: true,
		},
		{
			// [CheckConfig] rejects these two, but even without it they must not result in a server without TLS.
			name:    "cert_without_key",
			cert:    certFile,
			wantErr: true,
		},
		{
			name:    "key_without_cert",
			key:     keyFile,
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := serverTLSConfig(&config.Details{Webhook: config.Webhook{TLSCertFile: tt.cert, TLSKeyFile: tt.key}})
			if tt.wantErr {
				if err == nil {
					t.Error("serverTLSConfig() error = nil, want an error")
				}
				if got != nil {
					t.Errorf("serverTLSConfig() = %+v, want nil with an error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("serverTLSConfig() error = %v, want nil", err)
			}

			if tt.wantNil {
				if got != nil {
					t.Errorf("serverTLSConfig() = %+v, want nil", got)
				}
				return
			}
			if got == nil {
				t.Fatal("serverTLSConfig() = nil, want a TLS configuration")
			}
			if got.MinVersion != tls.VersionTLS13 {
				t.Errorf("serverTLSConfig() minimum version = %#x, want %#x", got.MinVersion, tls.VersionTLS13)
			}
			if len(got.Certificates) != 1 || !bytes.Equal(got.Certificates[0].Certificate[0], cert.Certificate[0]) {
				t.Error("serverTLSConfig() didn't load the certificate in the configured file")
			}
		})
	}
}

func TestProtocols(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		h2c  bool
	}{
		{name: "default"},
		{name: "h2c", h2c: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := protocols(&config.Details{Webhook: config.Webhook{H2C: tt.h2c}})
			if !tt.h2c {
				// The defaults of [http.Server] apply.
				if got != nil {
					t.Errorf("protocols() = %v, want nil", got)
				}
				return
			}

			if got == nil || !got.HTTP1() || !got.UnencryptedHTTP2() || got.HTTP2() {
				t.Errorf("protocols() = %v, want HTTP/1 and unencrypted HTTP/2", got)
			}
		})
	}
}

// writeKeyPair writes the given certificate and its private key to PEM files
// in a temporary directory, like the ones that the configuration refers to.
func writeKeyPair(t *testing.T, cert *tls.Certificate) (certFile, keyFile string) {
	t.Helper()

	dir := t.TempDir()
	certFile = filepath.Join(dir, "cert.pem")
	keyFile = filepath.Join(dir, "key.pem")

	writeFile(t, certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
	writeFile(t, keyFile, privateKeyPEM(t, cert.PrivateKey))
	return certFile, keyFile
}

func privateKeyPEM(t *testing.T, key any) []byte {
	t.Helper()

	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
}

func writeFile(t *testing.T, path string, data []byte) {
	t.Helper()

	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}
