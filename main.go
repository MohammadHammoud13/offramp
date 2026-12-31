package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"text/tabwriter"

	"splittunnel/engine"
)

func run(args []string) error {
	command := ""
	if len(args) > 0 {
		command, args = args[0], args[1:]
	}
	verbose := command == "run" && len(args) == 1 && args[0] == "--verbose"
	if (command != "run" && command != "apps") || (len(args) > 0 && !verbose) {
		return errors.New("usage: splittunnel run [--verbose] | splittunnel apps")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	config, err := engine.LoadConfig(filepath.Join(filepath.Dir(exe), "config.json"))
	if err != nil {
		return err
	}
	if command == "run" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return engine.Run(ctx, engine.NewControl(config.Direct, config.VPNFolders), os.Stdout, verbose)
	}
	apps, err := engine.Apps(config.Direct, config.VPNFolders)
	if err != nil {
		return err
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "APP\tCONNECTIONS\tROUTE")
	for _, a := range apps {
		fmt.Fprintf(w, "%s\t%d\t%s\n", a.Path, a.Connections, a.Route)
	}
	return w.Flush()
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
