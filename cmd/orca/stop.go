package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/ahmed0427/orca/internal/container"
)

func stopCommand(args []string) {
	flags := flag.NewFlagSet("stop", flag.ExitOnError)
	flags.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: %s stop CONTAINER_ID\n", os.Args[0])
	}
	flags.Parse(args)
	if flags.NArg() != 1 {
		flags.Usage()
		os.Exit(1)
	}

	id := flags.Arg(0)
	if err := container.Stop(id, 10*time.Second); err != nil {
		log.Fatalf("stop container failed: %v", err)
	}
	fmt.Printf("container with ID %s is stopped\n", id)
}
