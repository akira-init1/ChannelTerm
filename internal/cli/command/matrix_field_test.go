package command

import (
	"bytes"
	"context"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/cli/interactive"
	"github.com/akira-init1/ChannelTerm/internal/cli/terminalinput"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

func TestGuidedBooleanUsesFreshConsentAndExplicitTarget(t *testing.T) {
	for _, tc := range []struct {
		state   string
		answers []string
		target  string
	}{
		{"OFF", []string{"bad", "Y"}, "true"}, {"ON (built-in)", []string{"y"}, "false"},
		{"OFF", []string{""}, "true"}, {"ON", []string{""}, "false"}, {"ON", []string{"N"}, ""}, {"ON", []string{"Esc"}, ""},
		{"Unknown", nil, ""}, {"N/A", nil, ""},
	} {
		p := interactive.Page{Title: "Permissions", Fields: []interactive.Field{{Label: "Agent"}, {Key: "w", Label: "Write", Kind: interactive.Boolean}}, Rows: []interactive.Row{{ID: "id", Cells: []string{"Operator", tc.state}}}}
		var out bytes.Buffer
		calls := 0
		c := matrixConsole{out: &out, freshLine: func(context.Context, string) (string, error) {
			if calls >= len(tc.answers) {
				t.Fatal("unexpected confirmation", tc)
			}
			v := tc.answers[calls]
			calls++
			if v == "Esc" {
				return "", terminalinput.ErrPromptEscape
			}
			return v, nil
		}}
		sel, err := p.Parse("1W")
		if err != nil {
			t.Fatal(err)
		}
		var changed string
		_, err = c.editField(t.Context(), p, sel, func(s interactive.Selection) (bool, error) {
			if !s.Assigned || s.ReviewedState == nil || s.ID != "id" {
				t.Fatal(s)
			}
			changed = s.Value
			return true, nil
		})
		if changed != tc.target || calls != len(tc.answers) || (err != nil) != (len(tc.answers) == 0) {
			t.Fatal(tc, changed, err)
		}
		if calls > 0 && (!strings.Contains(out.String(), "> 1") || !strings.Contains(out.String(), "Editing: Operator / Write")) {
			t.Fatal(out.String())
		}
	}
}

func TestGuidedConfigEditRetriesInvalidValueAndRejectsStaleRevision(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	var out bytes.Buffer
	steps := []string{"B", "bad", "-2", "9600", "b", "38400", "q"}
	i := 0
	c := matrixConsole{out: &out, prompt: func(ctx context.Context, prompt string) (string, error) {
		if i == len(steps) {
			return "", io.EOF
		}
		if i == 5 {
			d, err := config.ReadDefaults(path)
			if err != nil {
				t.Fatal(err)
			}
			_, err = config.UpdateDefaults(ctx, path, d.Revision, func(d *config.UserDefaults) error { d.Serial.Defaults.BaudRate = new(19200); return nil })
			if err != nil {
				t.Fatal(err)
			}
		}
		v := steps[i]
		i++
		return v, nil
	}}
	if err := editDefaultsPage(t.Context(), c, path, "s"); err != nil {
		t.Fatal(err)
	}
	d, err := config.ReadDefaults(path)
	if err != nil || d.Serial.Defaults.BaudRate == nil || *d.Serial.Defaults.BaudRate != 19200 {
		t.Fatal(d, err)
	}
	for _, want := range []string{"requires an integer", "baud must be positive", "9600", "refresh", "> (b)   Baud"} {
		if !strings.Contains(out.String(), want) {
			t.Fatal(want, out.String())
		}
	}
}

func TestReviewedTimestampRejectsChangedState(t *testing.T) {
	var out bytes.Buffer
	s := newTerminalPresentation(nil, &out, nil, attachmentDisplay{})
	if err := s.setReviewedDisplay("t", "true", new(false)); err != nil {
		t.Fatal(err)
	}
	if err := s.setReviewedDisplay("t", "true", new(false)); !errors.Is(err, errDisplayChanged) {
		t.Fatal(err)
	}
	if !s.timestamps.Enabled() {
		t.Fatal("lost enabled state")
	}
}

func TestMatrixRefreshFailureRetainsSnapshotWithoutRepeatingWrite(t *testing.T) {
	var output bytes.Buffer
	inputs := []string{"1w+", "1w+", "r", "q"}
	c := matrixConsole{out: &output, prompt: func(context.Context, string) (string, error) {
		if len(inputs) == 0 {
			return "", io.EOF
		}
		line := inputs[0]
		inputs = inputs[1:]
		return line, nil
	}}
	writes, reads := 0, 0
	err := c.browse(t.Context(), func(c matrixConsole) (bool, error) {
		reads++
		if reads == 2 {
			return false, errors.New("temporary read failure")
		}
		state := "OFF"
		if writes > 0 {
			state = "ON"
		}
		p := interactive.Page{Fields: []interactive.Field{{Key: "w", Label: "Write", Kind: interactive.Boolean}}, Rows: []interactive.Row{{ID: "original", Cells: []string{state}}}, Actions: matrixNavigation()}
		again, err := c.interact(t.Context(), p, func(_ matrixConsole, s interactive.Selection) (bool, error) {
			if s.ID != "original" || s.Value != "true" {
				t.Fatal(s)
			}
			writes++
			return true, nil
		})
		return again, err
	})
	if err != nil || reads != 3 || writes != 1 || !strings.Contains(output.String(), "Previous action completed. Refresh failed") || !strings.Contains(output.String(), "List may be stale.") {
		t.Fatal(reads, writes, err, output.String())
	}
}
