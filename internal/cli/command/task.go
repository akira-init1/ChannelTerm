package command

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

func runTask(ctx context.Context, args []string, output io.Writer) error {
	const usage = "channelterm task interrupted [acknowledge TASK_ID]"
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		_, err := fmt.Fprintf(output, "Usage: %s\nInspect local Host interruption records. Verify the device outcome before acknowledging a record.\n", usage)
		return err
	}
	if args[0] != "interrupted" || !(len(args) == 1 || len(args) == 3 && args[1] == "acknowledge") {
		return errors.New("usage: " + usage)
	}
	store, err := config.DefaultTaskInterruptions()
	if err != nil {
		return err
	}
	if len(args) == 3 {
		return store.Acknowledge(ctx, args[2])
	}
	rows, err := store.List(ctx)
	if err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(rows)
}
