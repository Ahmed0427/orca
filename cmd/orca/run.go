package main

import (
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/ahmed0427/orca/internal/container"
)

func runCommand(args []string) {
	flags := flag.NewFlagSet("run", flag.ExitOnError)
	flags.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: %s run [OPTIONS] IMAGE [COMMAND...]\n\n", os.Args[0])
		fmt.Fprintf(os.Stderr, "Options:\n")
		flags.PrintDefaults()
	}

	detach := flags.Bool("d", false, "Run container in background and print container ID")
	portMap := flags.String("p", "", "Publish a port (hostPort:containerPort)")
	memory := flags.String("memory", "", "Memory limit (e.g. 256m)")
	cpu := flags.String("cpu", "", "CPU limit (e.g. 1.5 or 0.5)")
	pids := flags.String("pids", "", "Maximum number of processes")

	flags.Parse(args)

	if flags.NArg() < 1 {
		fmt.Fprintf(os.Stderr, "Error: image name required.\n\n")
		flags.Usage()
		os.Exit(1)
	}

	fullRef := parseRef(flags.Arg(0)).String()

	opts := container.Options{
		Ports: *portMap,
		Limits: container.Limits{
			Memory: *memory,
			CPU:    *cpu,
			Pids:   *pids,
		},
	}

	userCmd := flags.Args()[1:]
	img, err := openStore().Get(fullRef)
	if err != nil {
		log.Fatalf("run failed: %v", err)
	}
	c, err := container.Create(img, userCmd, opts)
	if err != nil {
		log.Fatalf("run failed: %v", err)
	}
	if err := c.Start(*detach); err != nil {
		log.Fatalf("run failed: %v", err)
	}
	if c.ExitCode != nil && *c.ExitCode != 0 {
		os.Exit(*c.ExitCode)
	}
}
