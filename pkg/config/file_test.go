package config_test

import (
	"cmp"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/pelletier/go-toml/v2"

	"needful-t.ee/expeditor/pkg/config"
)

const validTOML = `
[webhook]
address = "localhost:1234"
tls_cert_file = "cert.pem"
tls_key_file = "key.pem"
h2c = true

[temporal]
address = "localhost:5678"
namespace = "custom_ns"
task_queue = "custom_tq"
no_version = true
`

func TestParseFile(t *testing.T) {
	// Default values and validation aren't this package's job: see the "CheckConfig" functions of the other packages.
	custom := &config.Details{
		Webhook: config.Webhook{
			Address:     "localhost:1234",
			TLSCertFile: "cert.pem",
			TLSKeyFile:  "key.pem",
			H2C:         true, // Invalid with TLS, but parsing doesn't validate.
		},
		Temporal: config.Temporal{
			Address:   "localhost:5678",
			Namespace: "custom_ns",
			TaskQueue: "custom_tq",
			NoVersion: true,
		},
	}

	tests := []struct {
		name      string
		file      string // File to create, with "data" (if not empty), and parse (unless "path" is set).
		data      string
		dir       string // Directory to create (if not empty).
		path      string // Path to parse (default = "file").
		mustExist bool
		want      *config.Details
		wantErr   func(error) bool
		wantLine  string // Offending line of "data", which the error's message shows with the path of "file".
	}{
		{
			name: "optional_default_file_not_found",
			path: config.DefaultFilePath,
			want: &config.Details{},
		},
		{
			name: "optional_default_file_found",
			file: config.DefaultFilePath,
			data: validTOML,
			want: custom,
		},
		{
			name:      "required_default_file_not_found",
			path:      config.DefaultFilePath,
			mustExist: true,
			wantErr:   func(err error) bool { return errors.Is(err, os.ErrNotExist) },
		},
		{
			name:      "required_default_file_found",
			file:      config.DefaultFilePath,
			data:      validTOML,
			mustExist: true,
			want:      custom,
		},
		{
			name:    "directory_instead_of_default_file",
			dir:     config.DefaultFilePath,
			path:    config.DefaultFilePath,
			wantErr: func(err error) bool { return errors.Is(err, syscall.EISDIR) },
		},
		{
			name:    "directory_instead_of_custom_file",
			dir:     "custom_dir",
			path:    "custom_dir",
			wantErr: func(err error) bool { return errors.Is(err, syscall.EISDIR) },
		},
		{
			name:      "required_custom_file_not_found",
			path:      "missing_file.toml",
			mustExist: true,
			wantErr:   func(err error) bool { return errors.Is(err, os.ErrNotExist) },
		},
		{
			name:      "empty_path", // Neither "path" nor "file" is set.
			mustExist: true,
			wantErr:   func(err error) bool { return err != nil },
		},
		{
			name:     "invalid_file",
			file:     "invalid.toml",
			data:     "kaboom!",
			wantErr:  func(err error) bool { return errors.As(err, new(*toml.DecodeError)) },
			wantLine: "kaboom!",
		},
		{
			name:     "unknown_field",
			file:     "unknown.toml",
			data:     "[temporal]\nkaboom = true\n",
			wantErr:  func(err error) bool { return errors.As(err, new(*toml.StrictMissingError)) },
			wantLine: "kaboom = true",
		},
		{
			name:     "wrong_value_type",
			file:     "wrong.toml",
			data:     "[temporal]\naddress = 7233\n",
			wantErr:  func(err error) bool { return errors.As(err, new(*toml.DecodeError)) },
			wantLine: "address = 7233",
		},
		{
			name: "valid_empty_file",
			file: "empty.toml",
			want: &config.Details{},
		},
		{
			name: "valid_partial_file",
			file: "partial.toml",
			data: "[temporal]\nnamespace = \"custom\"\n",
			want: &config.Details{
				Temporal: config.Temporal{
					Namespace: "custom",
				},
			},
		},
		{
			name: "valid_full_file",
			file: "full.toml",
			data: validTOML,
			want: custom,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())

			if tt.dir != "" {
				if err := os.MkdirAll(tt.dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if tt.file != "" {
				if err := os.MkdirAll(filepath.Dir(tt.file), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(tt.file, []byte(tt.data), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			got, gotErr := config.ParseFile(cmp.Or(tt.path, tt.file), tt.mustExist)
			switch {
			case tt.wantErr == nil && gotErr != nil:
				t.Fatalf("ParseFile() error = %v, want nil", gotErr)
			case tt.wantErr != nil && !tt.wantErr(gotErr):
				t.Fatalf("ParseFile() error = %#v, which isn't the expected error", gotErr)
			}

			// A decoding error is the one whose text matters: it must show the user where the problem is.
			if tt.wantLine != "" {
				for _, want := range []string{strconv.Quote(tt.file), tt.wantLine} {
					if msg := gotErr.Error(); !strings.Contains(msg, want) {
						t.Errorf("ParseFile() error message = %q, want it to contain %q", msg, want)
					}
				}
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ParseFile() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestParseFileUnreadable(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("file permissions aren't enforced on Windows or for the root user")
	}

	path := filepath.Join(t.TempDir(), "unreadable.toml")
	if err := os.WriteFile(path, nil, 0o000); err != nil {
		t.Fatal(err)
	}

	if _, err := config.ParseFile(path, true); !errors.Is(err, os.ErrPermission) {
		t.Errorf("ParseFile() error = %v, want %v", err, os.ErrPermission)
	}
}
