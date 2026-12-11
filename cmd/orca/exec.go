package main

import (
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/ahmed0427/orca/internal/container"
)

func execCommand(args []string) {
	flags := flag.NewFlagSet("exec", flag.ExitOnError)
	flags.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: %s exec CONTAINER_ID CMD...\n", os.Args[0])
	}
	flags.Parse(args)
	if flags.NArg() < 2 {
		flags.Usage()
		os.Exit(1)
	}

	userCmd := flags.Args()[1:]
	code, err := container.Exec(flags.Arg(0), userCmd)
	if err != nil {
		log.Fatalf("exec failed: %v", err)
	}
	os.Exit(code)
}
