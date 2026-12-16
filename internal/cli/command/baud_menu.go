package command

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/cli/interactive"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

var baudPresets = [...]int{1200, 2400, 4800, 9600, 19200, 38400, 57600, 115200, 230400, 460800, 921600, 1500000}

func (info connectionInfo) changeSharedBaud(ctx context.Context, expected, rate int) (config.SerialProfile, error) {
	host, err := localSSHHostEndpoint(info.endpoint)
	if err != nil {
		return config.SerialProfile{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	reply, err := localHostRequest(ctx, host.Host, sshSetupMessage{
		Kind: "serial-baud", MCPPath: host.EscapedPath(), SessionID: info.id, Reference: info.reference,
		ExpectedBaud: expected, BaudRate: rate, Approved: true,
	})
	if err != nil {
		return config.SerialProfile{}, err
	}
	if reply.Serial == nil || reply.Serial.Port != info.target || reply.Serial.BaudRate != rate {
		return config.SerialProfile{}, errors.New("cannot verify the new baud rate")
	}
	return *reply.Serial, nil
}

func (info connectionInfo) baudUnavailable() string {
	if !info.isSerial() {
		return "Baud rate is only available for serial connections."
	}
	if info.baud > 0 {
		return "Update the Host to enable baud rate changes."
	}
	return "Baud control requires a compatible local Host."
}

func (info connectionInfo) readSharedBaud(ctx context.Context) (config.SerialProfile, error) {
	details := localConnectionDetails(ctx, info.endpoint, info.id, "serial-info")
	if details.Serial == nil || details.Serial.Port != info.target || !details.CanSetBaud {
		return config.SerialProfile{}, errors.New("cannot verify the current baud rate, check the local Host")
	}
	return *details.Serial, nil
}

// Other viewers can change the rate while this menu is open.
func (m *terminalMenu) refreshBaud(ctx context.Context) error {
	if m.info.readBaud == nil {
		return nil
	}
	profile, err := m.info.readBaud(ctx)
	if err != nil {
		return err
	}
	if m.info.baud == profile.BaudRate {
		return nil
	}
	return m.showBaud(profile)
}

func (m *terminalMenu) selectBaud(ctx context.Context) error {
	if m.input.Page == interactive.MenuConfirmBaud {
		if !m.reviewShown.Load() {
			return nil
		}
		return m.applyBaud(ctx, m.input.PendingBaud)
	}
	if m.input.Choice == "" {
		m.home("")
		return nil
	}
	rate, err := baudChoice(m.input)
	if err != nil {
		m.input.Choice = ""
		m.notice = err.Error()
		return nil
	}
	// Even a choice that matches the cached value may change the live port.
	// The Host checks the reviewed rate again when applying the change.
	if err := m.refreshBaud(ctx); err != nil {
		m.home(err.Error())
		return nil
	}
	if rate == m.info.baud {
		m.home("Baud rate unchanged")
		return nil
	}
	if !m.info.private {
		m.input = interactive.MenuInput{Page: interactive.MenuConfirmBaud, PendingBaud: rate}
		return nil
	}
	return m.applyBaud(ctx, rate)
}

func (m *terminalMenu) applyBaud(ctx context.Context, rate int) error {
	profile, err := m.info.setBaud(ctx, m.info.baud, rate)
	if err != nil {
		m.home(errors.Join(err, m.refreshBaud(ctx)).Error())
		return nil
	}
	previous := m.info.baud
	if err := m.showBaud(profile); err != nil {
		return err
	}
	m.done(fmt.Sprintf("Baud changed: %d → %d", previous, profile.BaudRate))
	return nil
}

func (m *terminalMenu) showBaud(profile config.SerialProfile) error {
	// Resize callbacks can still hold a copy of the previous menu view.
	// Replace the snapshot rather than mutating a profile shared with it.
	m.info.serial = &profile
	m.info.baud = profile.BaudRate
	return m.display.SetTarget(m.info.fields().Target)
}

// Numbered choices and literal rates are separate so b=8 never means 115200.
func baudChoice(input interactive.MenuInput) (int, error) {
	value, err := strconv.ParseUint(input.Choice, 10, 32)
	if input.Page == interactive.MenuCustomBaud {
		if err != nil || value == 0 {
			return 0, errors.New("Enter a positive 32-bit baud rate")
		}
		return int(value), nil
	}
	if err != nil || value == 0 || value > uint64(len(baudPresets)) {
		return 0, errors.New("Enter 1-12 or press c for a custom rate")
	}
	return baudPresets[value-1], nil
}

func (v menuView) baudList(cols int) []string {
	line := func(i int) string {
		key := fmt.Sprintf("[%d]", i+1)
		rate := fmt.Sprintf("%-8d", baudPresets[i])
		if baudPresets[i] == v.info.baud {
			rate = v.paint("92", rate+"●")
		} else {
			rate += " "
		}
		return v.paint("96", fmt.Sprintf(" %-5s", key)) + rate
	}
	body := []string{fmt.Sprintf(" Current    %d", v.info.baud), ""}
	half := len(baudPresets) / 2
	for i := 0; i < half; i++ {
		body = append(body, line(i)+strings.Repeat(" ", max(0, min(5, cols-30)))+line(i+half))
	}
	custom := " " + v.paint("96", "[c]") + "  " + v.paint("93", "Custom...")
	for _, rate := range baudPresets {
		if v.info.baud == rate {
			return append(body, "", custom)
		}
	}
	return append(body, "", custom+v.paint("92", "  ●"))
}
