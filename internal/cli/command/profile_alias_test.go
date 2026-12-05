package command

import (
	"bytes"
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	serialtransport "github.com/akira-init1/ChannelTerm/internal/core/transport/serial"
)

func TestDiscoveredAliasOfflineAndRenamesExactChannel(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	t.Setenv(config.ChannelCatalogDirectoryEnv, t.TempDir())
	keys := []string{"1n", "First", "1n=Second", "q"}
	var output bytes.Buffer
	c := matrixConsole{out: &output, scanPorts: func(context.Context) ([]serialtransport.Port, error) {
		return []serialtransport.Port{{Name: "fixture"}}, nil
	},
		prompt: func(context.Context, string) (string, error) {
			if len(keys) == 0 {
				return "", io.EOF
			}
			v := keys[0]
			keys = keys[1:]
			return v, nil
		},
		confirm: func(context.Context, string) (bool, error) { return true, nil }}
	s := config.SerialStore(path)
	if err := showProfileList(t.Context(), c, false, path, s, serialProfilePage, nil); err != nil {
		t.Fatal(err)
	}
	list, err := s.List()
	if err != nil || len(list.Connections) != 1 {
		t.Fatal(list, err, output.String())
	}
	profile := list.Connections[0]
	catalog, _ := config.DefaultChannelCatalog()
	ch, err := catalog.ByID(profile.ChannelID)
	if err != nil || profile.Name != "First" || ch.Name != "Second" || ch.Endpoint != "fixture" || !strings.Contains(output.String(), "Channel renamed: First -> Second.") || !strings.Contains(output.String(), "OS reports: fixture") {
		t.Fatal(profile, ch, err, output.String())
	}
}
