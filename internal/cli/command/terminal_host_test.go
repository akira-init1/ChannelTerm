package command

import (
	"context"
	"errors"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/device"
)

func TestTerminalHostStartsOnlyConfiguredDiscovery(t *testing.T) {
	for _, withDevices := range []bool{false, true} {
		var deps app.Dependencies
		if withDevices {
			deps.Devices = newTestDeviceRegistry(t)
		}
		h, err := startTerminalHost(t.Context(), deps, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = h.Close() })
		if _, ok := h.tools.Get("terminal_list_devices"); !ok {
			t.Fatal("missing compatibility tool")
		}
		_, err = h.application.DeviceSnapshot(t.Context())
		if withDevices && err != nil || !withDevices && !errors.Is(err, app.ErrNilDeviceRegistry) {
			t.Fatalf("configured discovery = %v, snapshot error = %v", withDevices, err)
		}
		if err := h.Close(); err != nil {
			t.Fatal(err)
		}
		if withDevices && !errors.Is(deps.Devices.Start(t.Context()), device.ErrRegistryClosed) {
			t.Fatal("Host shutdown did not release discovery")
		}
	}
}

func TestTerminalHostUnwindsFailedDiscovery(t *testing.T) {
	failure := errors.New("scanner unavailable")
	devices, err := device.NewRegistry(device.ScannerFunc(func(context.Context) ([]device.Endpoint, error) {
		return nil, failure
	}))
	if err != nil {
		t.Fatal(err)
	}
	h, err := startTerminalHost(t.Context(), app.Dependencies{Devices: devices}, nil)
	if h != nil || !errors.Is(err, failure) {
		t.Fatalf("failed startup returned host %v, error %v", h, err)
	}
	if err := devices.Start(t.Context()); !errors.Is(err, device.ErrRegistryClosed) {
		t.Fatalf("registry remained usable after failed Host startup: %v", err)
	}
}

func TestTerminalHostReleasesDiscoveryOnApplicationError(t *testing.T) {
	devices := newTestDeviceRegistry(t)
	h, err := startTerminalHost(t.Context(), app.Dependencies{Devices: devices, Policy: "invalid"}, nil)
	if h != nil || err == nil {
		t.Fatalf("invalid policy returned host %v, error %v", h, err)
	}
	if err := devices.Start(t.Context()); !errors.Is(err, device.ErrRegistryClosed) {
		t.Fatalf("started registry remained usable after construction error: %v", err)
	}
}
