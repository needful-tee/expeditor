// Package config defines and parses the application's configuration details from a TOML file.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/pelletier/go-toml/v2"
	"go.temporal.io/sdk/client"
)

// DefaultFilePath is the default path to the TOML configuration file.
var DefaultFilePath = filepath.Join("config", "expo.toml")

// DefaultTaskQueue is the default task queue for Expeditor's Temporal workers.
const DefaultTaskQueue = "expeditor"

type (
	// Details parsed from the TOML configuration file.
	Details struct {
		Temporal Temporal `toml:"temporal"`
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
// its path explicitly. Otherwise, this function returns the default configuration.
func ParseFile(path string, mustExist bool) (*Details, error) {
	if path == "" {
		return nil, errors.New("config file path can't be empty if specified") // [filepath.Clean] would turn it into ".".
	}

	path = filepath.Clean(path)
	f, err := os.Open(path) //gosec:disable G304 // Modifiable by design.
	switch {
	case !mustExist && errors.Is(err, os.ErrNotExist):
		return checkDetails(&Details{}) // Rely only on default values.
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

	return checkDetails(cfg)
}

func checkDetails(cfg *Details) (*Details, error) {
	if cfg.Temporal.Address == "" {
		cfg.Temporal.Address = client.DefaultHostPort
	}
	if cfg.Temporal.Namespace == "" {
		cfg.Temporal.Namespace = client.DefaultNamespace
	}
	if cfg.Temporal.TaskQueue == "" {
		cfg.Temporal.TaskQueue = DefaultTaskQueue
	}
	if strings.HasPrefix(cfg.Temporal.TaskQueue, "__temporal_") {
		return nil, fmt.Errorf("invalid Temporal task queue: the prefix %q is reserved", "__temporal_")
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
