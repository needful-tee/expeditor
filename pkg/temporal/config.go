package temporal

import (
	"errors"
	"strings"

	"go.temporal.io/sdk/client"

	"needful-t.ee/expeditor/pkg/config"
)

// Default configuration values.
const (
	DefaultAddress   = client.DefaultHostPort  // "localhost:7233".
	DefaultNamespace = client.DefaultNamespace // "default".
	DefaultTaskQueue = "expeditor"
)

// CheckConfig validates the configuration details which are relevant to this package.
// It may set default values for missing fields, and return an error for invalid values.
func CheckConfig(cfg *config.Details) error {
	if cfg.Temporal.Address == "" {
		cfg.Temporal.Address = DefaultAddress
	}
	if cfg.Temporal.Namespace == "" {
		cfg.Temporal.Namespace = DefaultNamespace
	}
	if cfg.Temporal.TaskQueue == "" {
		cfg.Temporal.TaskQueue = DefaultTaskQueue
	}

	if strings.HasPrefix(cfg.Temporal.TaskQueue, "__temporal_") {
		return errors.New(`invalid Temporal task queue: the prefix "__temporal_" is reserved`)
	}
	return nil
}
