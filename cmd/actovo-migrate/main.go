package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/migration"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, output, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: actovo-migrate inspect|import|resume [options]")
	}
	flags := flag.NewFlagSet("actovo-migrate "+args[0], flag.ContinueOnError)
	flags.SetOutput(stderr)
	destination := flags.String("destination", "", "New ACTOVO state directory")
	var source, selection, id *string
	switch args[0] {
	case "inspect", "import":
		source = flags.String("source", "", "AgentDock state directory")
		if args[0] == "import" {
			selection = flags.String("selection", "", "JSON file with selected import categories")
		}
	case "resume":
		id = flags.String("import-id", "", "Import transaction ID")
	default:
		return fmt.Errorf("unknown import command %q", args[0])
	}
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 || *destination == "" || source != nil && *source == "" || selection != nil && *selection == "" || id != nil && *id == "" {
		return errors.New("required import options are missing or an extra argument was provided")
	}
	var result any
	var err error
	switch args[0] {
	case "inspect":
		result, err = migration.Inspect(*source, *destination)
	case "import":
		result, err = migration.Import(ctx, *source, *destination, *selection)
	case "resume":
		result, err = migration.Resume(ctx, *destination, *id)
	}
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(output)
	encoder.SetIndent("", "  ")
	return encoder.Encode(result)
}
