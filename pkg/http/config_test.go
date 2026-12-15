package http_test

import (
	"reflect"
	"testing"

	"needful-t.ee/expeditor/pkg/config"
	"needful-t.ee/expeditor/pkg/http"
)

func TestCheckConfig(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		cfg     config.Webhook
		want    config.Webhook
		wantErr bool
	}{
		{
			name: "default_address",
			want: config.Webhook{Address: http.DefaultAddress},
		},
		{
			name: "custom_address",
			cfg:  config.Webhook{Address: "localhost:1234"},
			want: config.Webhook{Address: "localhost:1234"},
		},
		{
			name: "address_without_host",
			cfg:  config.Webhook{Address: ":1234"},
			want: config.Webhook{Address: ":1234"},
		},
		{
			name:    "address_without_port",
			cfg:     config.Webhook{Address: "localhost"},
			wantErr: true,
		},
		{
			name:    "address_with_empty_port",
			cfg:     config.Webhook{Address: "localhost:"},
			wantErr: true,
		},
		{
			name:    "address_with_port_out_of_range",
			cfg:     config.Webhook{Address: "127.0.0.1:123737"},
			wantErr: true,
		},
		{
			name:    "address_with_named_port",
			cfg:     config.Webhook{Address: "localhost:http"},
			wantErr: true,
		},
		{
			// The files don't have to exist: they are read only when the HTTP webhook starts.
			name: "tls",
			cfg:  config.Webhook{TLSCertFile: "cert.pem", TLSKeyFile: "key.pem"},
			want: config.Webhook{Address: http.DefaultAddress, TLSCertFile: "cert.pem", TLSKeyFile: "key.pem"},
		},
		{
			name:    "tls_cert_without_key",
			cfg:     config.Webhook{TLSCertFile: "cert.pem"},
			wantErr: true,
		},
		{
			name:    "tls_key_without_cert",
			cfg:     config.Webhook{TLSKeyFile: "key.pem"},
			wantErr: true,
		},
		{
			name: "h2c",
			cfg:  config.Webhook{H2C: true},
			want: config.Webhook{Address: http.DefaultAddress, H2C: true},
		},
		{
			name:    "h2c_with_tls",
			cfg:     config.Webhook{TLSCertFile: "cert.pem", TLSKeyFile: "key.pem", H2C: true},
			wantErr: true,
		},
		{
			name:    "h2c_with_tls_cert_only",
			cfg:     config.Webhook{TLSCertFile: "cert.pem", H2C: true},
			wantErr: true,
		},
		{
			name:    "h2c_with_tls_key_only",
			cfg:     config.Webhook{TLSKeyFile: "key.pem", H2C: true},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// The other sections must stay as they are.
			other := config.Temporal{Address: "localhost:5678", NoVersion: true}
			got := &config.Details{Webhook: tt.cfg, Temporal: other}

			err := http.CheckConfig(got)
			if tt.wantErr {
				if err == nil {
					t.Error("CheckConfig() error = nil, want an error")
				}
				return
			}
			if err != nil {
				t.Fatalf("CheckConfig() error = %v, want nil", err)
			}

			want := &config.Details{Webhook: tt.want, Temporal: other}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("CheckConfig() result = %+v, want %+v", got, want)
			}
		})
	}
}
