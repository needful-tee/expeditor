// Package config parses the application's command-line flags,
// and its configuration details from a TOML file.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/pelletier/go-toml/v2"
)

// DefaultFilePath is the default path to the TOML configuration file.
var DefaultFilePath = filepath.Join("config", "expo.toml")

type (
	// Details parsed from the TOML configuration file.
	Details struct {
		Webhook  Webhook  `toml:"webhook"`
		Temporal Temporal `toml:"temporal"`
	}

	// Webhook holds the configuration details of the HTTP webhook.
	Webhook struct {
		Address     string `toml:"address"`
		TLSCertFile string `toml:"tls_cert_file"`
		TLSKeyFile  string `toml:"tls_key_file"`
		H2C         bool   `toml:"h2c"`
	}

	// Temporal holds the configuration details of the Temporal worker.
	Temporal struct {
		Address   string `toml:"address"`
		Namespace string `toml:"namespace"`
		TaskQueue string `toml:"task_queue"`
		NoVersion bool   `toml:"no_version"` // For local development without worker versioning.
	}
)

// ParseFile parses the TOML configuration file at the given path and returns its contents.
// A file that doesn't exist is an error only if it's required, i.e. if the user specified
// its path explicitly. Otherwise, this function returns an empty configuration.
// Defaults and validation are implemented per package and applied afterwards.
func ParseFile(path string, mustExist bool) (*Details, error) {
	return parseFile(openFile, path, mustExist)
}

// openFile opens a file of the operating system for reading.
func openFile(path string) (fs.File, error) {
	f, err := os.Open(path) //gosec:disable G304 // Modifiable by design.
	if err != nil {
		return nil, err // Not "f": a nil [*os.File] in an [fs.File] isn't a nil [fs.File].
	}
	return f, nil
}

// parseFile implements [ParseFile] with the given function to open the file,
// so that tests can simulate failures that are hard to reproduce with real files.
func parseFile(open func(path string) (fs.File, error), path string, mustExist bool) (*Details, error) {
	if path == "" {
		return nil, errors.New("config file path can't be empty if specified") // [filepath.Clean] would turn it into ".".
	}

	path = filepath.Clean(path)
	f, err := open(path)
	switch {
	case !mustExist && errors.Is(err, os.ErrNotExist):
		return &Details{}, nil // Rely only on default values.
	case err != nil:
		return nil, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		// Without this check, decoding fails with a more confusing error.
		return nil, &fs.PathError{Op: "read", Path: path, Err: syscall.EISDIR}
	}

	cfg := new(Details)
	if err := toml.NewDecoder(f).DisallowUnknownFields().Decode(cfg); err != nil {
		return nil, newParseError(path, err)
	}
	return cfg, nil
}

// parseError adds to TOML decoding errors the details that [error.Error] leaves out:
// the path of the configuration file, and the lines and columns of the problems in it.
type parseError struct {
	err     error
	path    string
	details string
}

func newParseError(path string, err error) error {
	pe := &parseError{err: err, path: path, details: " " + err.Error()}

	// [toml.StrictMissingError] wraps multiple [toml.DecodeError]s, so check for it first.
	if strictErr, ok := errors.AsType[*toml.StrictMissingError](err); ok {
		pe.details = "\n" + strictErr.String()
	} else if decodeErr, ok := errors.AsType[*toml.DecodeError](err); ok {
		pe.details = "\n" + decodeErr.String()
	}

	return pe
}

func (e *parseError) Error() string {
	return fmt.Sprintf("invalid config file %q:%s", e.path, e.details)
}

func (e *parseError) Unwrap() error {
	return e.err
}
