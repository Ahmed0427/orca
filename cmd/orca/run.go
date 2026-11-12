package main

import (
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/ahmed0427/orca/internal/container"
	"github.com/ahmed0427/orca/internal/registry"
)

func runCommand(args []string) {
	flags := flag.NewFlagSet("run", flag.ExitOnError)
	flags.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: %s run [OPTIONS] IMAGE [COMMAND...]\n\n", os.Args[0])
		fmt.Fprintf(os.Stderr, "Options:\n")
		flags.PrintDefaults()
	}

	detach := flags.Bool("d", false, "Run container in background and print container ID")
	portMap := flags.String("p", "", "port mapping")
	memory := flags.String("memory", "", "Memory limit (e.g. 256m)")
	cpu := flags.String("cpu", "", "CPU limit (e.g. 1.5 or 0.5)")
	pids := flags.String("pids", "", "Maximum number of processes")

	flags.Parse(args)

	if flags.NArg() < 1 {
		fmt.Fprintf(os.Stderr, "Error: image name required.\n\n")
		flags.Usage()
		os.Exit(1)
	}

	host, namespace, repo, tag := registry.ParseImageTarget(flags.Arg(0))
	fullRef := registry.FullRef(host, namespace, repo, tag)

	opts := container.RunOptions{
		Detach:  *detach,
		PortMap: *portMap,
		Limits: container.CgroupSpecs{
			MemoryMax: *memory,
			CPUMax:    *cpu,
			PidsMax:   *pids,
		},
	}

	userCmd := flags.Args()[1:] // everything after image becomes COMMAND
	if err := container.RunImage(fullRef, userCmd, opts); err != nil {
		log.Fatalf("run failed: %v", err)
	}
}
