package http

import (
	"errors"
	"fmt"
	"net"
	"strconv"

	"needful-t.ee/expeditor/pkg/config"
)

// DefaultAddress is the default local TCP address for the HTTP webhook to listen on:
// all the network interfaces, over IPv4 and IPv6, so it also works inside containers.
const DefaultAddress = ":13737"

// CheckConfig validates the configuration details which are relevant to this package.
// It may set default values for missing fields, and return an error for invalid values.
func CheckConfig(cfg *config.Details) error {
	if cfg.Webhook.Address == "" {
		cfg.Webhook.Address = DefaultAddress
	}

	_, port, err := net.SplitHostPort(cfg.Webhook.Address)
	if err != nil {
		return fmt.Errorf("invalid HTTP address: %w", err)
	}
	if _, err := strconv.ParseUint(port, 10, 16); err != nil {
		return fmt.Errorf("invalid HTTP address %q: the port must be an unsigned integer up to 65535", cfg.Webhook.Address)
	}

	// The files themselves are read and checked only when the HTTP webhook starts.
	hasCert, hasKey := cfg.Webhook.TLSCertFile != "", cfg.Webhook.TLSKeyFile != ""
	switch {
	case hasCert && !hasKey:
		return errors.New("invalid HTTP webhook config: tls_cert_file is set without tls_key_file")
	case hasKey && !hasCert:
		return errors.New("invalid HTTP webhook config: tls_key_file is set without tls_cert_file")
	case hasCert && cfg.Webhook.H2C:
		return errors.New("invalid HTTP webhook config: h2c can't be combined with tls_cert_file and tls_key_file")
	}
	return nil
}
