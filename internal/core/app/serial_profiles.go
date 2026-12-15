package app

import (
	"context"
	"errors"
	"strings"
	"unicode"

	serialtransport "github.com/akira-init1/ChannelTerm/internal/core/transport/serial"
)

// ListHostSerialProfiles returns the Host's validated inventory. A partial list
// could cause a client to select the wrong device. Do not expose file paths or
// unrelated settings from parser diagnostics.
func (a *Application) ListHostSerialProfiles(ctx context.Context) ([]SerialProfileInfo, error) {
	profiles, err := a.ListSerialProfiles(ctx, "")
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, errors.New("cannot read or parse Host serial configuration")
	}
	for _, row := range profiles {
		name, p := row.Name, row.Profile
		if name == "" || strings.TrimSpace(name) != name || strings.TrimSpace(p.Port) == "" || strings.ContainsFunc(name, unicode.IsControl) || strings.ContainsFunc(p.Port, unicode.IsControl) {
			return nil, errors.New("invalid Host serial profile name or port")
		}
		// New validates settings without connecting to the physical port.
		if _, err := serialtransport.New(serialProfileToTransportConfig(p)); err != nil {
			return nil, errors.New("invalid Host serial profile settings; check ports and line parameters")
		}
	}
	return profiles, nil
}
