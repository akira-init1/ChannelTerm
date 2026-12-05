package config

import (
	"errors"
	"strings"
)

var (
	// ErrProfileNotFound is returned when a named serial profile does not exist.
	ErrProfileNotFound = errors.New("connection profile not found")
	// ErrSerialPortRequired is returned when the final serial settings have no port.
	ErrSerialPortRequired = errors.New("serial port is required")
)

// SerialProfile is the resolved serial configuration passed to the opening service.
type SerialProfile struct {
	Port        string `toml:"port,omitempty"`
	BaudRate    int    `toml:"baud,omitempty"`
	DataBits    int    `toml:"data_bits,omitempty"`
	Parity      string `toml:"parity,omitempty"`
	StopBits    string `toml:"stop_bits,omitempty"`
	FlowControl string `toml:"flow_control,omitempty"`
	Wake        bool   `toml:"wake"`
}

// SerialOverrides represents serial values explicitly supplied by an adapter.
// Nil fields leave the resolved profile unchanged, preserving the distinction
// between an omitted CLI flag or MCP property and one set to its default value.
type SerialOverrides struct {
	Port        *string `json:"port,omitempty"`
	BaudRate    *int    `json:"baud,omitempty"`
	DataBits    *int    `json:"data_bits,omitempty"`
	Parity      *string `json:"parity,omitempty"`
	StopBits    *string `json:"stop_bits,omitempty"`
	FlowControl *string `json:"flow_control,omitempty"`
	Wake        *bool   `json:"wake,omitempty"`
}

// RequireSerialPort returns an error when profile does not name a serial port.
func RequireSerialPort(profile SerialProfile) error {
	if strings.TrimSpace(profile.Port) == "" {
		return ErrSerialPortRequired
	}
	return nil
}
