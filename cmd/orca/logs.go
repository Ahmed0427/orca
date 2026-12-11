package main

import (
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/ahmed0427/orca/internal/container"
)

func logsCommand(args []string) {
	flags := flag.NewFlagSet("logs", flag.ExitOnError)
	flags.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: %s logs CONTAINER_ID\n", os.Args[0])
	}
	flags.Parse(args)
	if flags.NArg() != 1 {
		flags.Usage()
		os.Exit(1)
	}

	id := flags.Arg(0)
	if err := container.Logs(id, os.Stdout); err != nil {
		log.Fatalf("container logs failed: %v", err)
	}
}
