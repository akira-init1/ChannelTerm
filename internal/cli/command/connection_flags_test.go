package command

import (
	"flag"
	"io"
	"reflect"
	"testing"
)

func TestConnectionFlagsInterleaveDestinationAndOptions(t *testing.T) {
	flags := flag.NewFlagSet("ssh", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var paths identityFlags
	flags.Var(&paths, "i", "")
	port := flags.Int("p", 22, "")
	share := flags.Bool("shared", false, "")
	args := []string{"-i", "-first", "op@example.test", "--shared", "-i=second", "-p", "2222", "--", "-literal"}
	parse := func(args []string) error {
		ordered, err := interspersedFlagArgs(flags, args)
		if err != nil {
			return err
		}
		return flags.Parse(ordered)
	}
	if err := parse(args); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(paths, identityFlags{"-first", "second"}) || *port != 2222 || !*share ||
		!reflect.DeepEqual(flags.Args(), []string{"op@example.test", "-literal"}) {
		t.Fatalf("paths %v port %d shared %t operands %v", paths, *port, *share, flags.Args())
	}
	for _, args := range [][]string{{"host", "-i"}, {"host", "--unknown"}, {"host", "---p=22"}} {
		if err := parse(args); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
}
