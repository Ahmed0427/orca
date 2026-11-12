package main

import (
	"encoding/hex"
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/ahmed0427/orca/internal/container"
	"github.com/ahmed0427/orca/internal/image"
	"github.com/ahmed0427/orca/internal/registry"
)

func rmCommand(args []string) {
	flags := flag.NewFlagSet("rm", flag.ExitOnError)
	flags.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: %s rm IMAGE\n", os.Args[0])
	}
	flags.Parse(args)
	if flags.NArg() < 1 {
		flags.Usage()
		os.Exit(1)
	}

	if flags.Arg(0) == "all" {
		containers, err := container.ListContainers()
		if err != nil {
			log.Fatalf("failed to remove all containers: %v\n", err)
		}
		for _, id := range containers {
			if err := container.RemoveContainer(id); err != nil {
				log.Fatalf("remove conatiner failed: %v", err)
			}
		}
		container.CleanupNet()
		fmt.Println("all containers are removed")
		return
	}

	if !isValidHex(flags.Arg(0)) {
		host, namespace, repo, tag := registry.ParseImageTarget(flags.Arg(0))
		fullRef := registry.FullRef(host, namespace, repo, tag)
		if err := image.RemoveImage(fullRef); err != nil {
			log.Fatalf("remove image failed: %v", err)
		}
		fmt.Printf("image %s is removed\n", flags.Arg(0))
	} else {
		if err := container.RemoveContainer(flags.Arg(0)); err != nil {
			log.Fatalf("remove conatiner failed: %v", err)
		}
		fmt.Printf("conatiner with ID %s is removed\n", flags.Arg(0))
	}
}

func isValidHex(s string) bool {
	_, err := hex.DecodeString(s)
	return err == nil
}
