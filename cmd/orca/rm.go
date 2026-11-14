package main

import (
	"encoding/hex"
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/ahmed0427/orca/internal/container"
)

func rmCommand(args []string) {
	flags := flag.NewFlagSet("rm", flag.ExitOnError)
	flags.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: %s rm IMAGE|CONTAINER_ID|all\n", os.Args[0])
	}
	flags.Parse(args)
	if flags.NArg() < 1 {
		flags.Usage()
		os.Exit(1)
	}

	if flags.Arg(0) == "all" {
		containers, err := container.IDs()
		if err != nil {
			log.Fatalf("failed to remove all containers: %v", err)
		}
		failed := false
		for _, id := range containers {
			if err := container.Remove(id); err != nil {
				log.Printf("remove container failed: %v", err) // keep going: one broken container shouldn't block the rest
				failed = true
			}
		}
		container.DefaultBridge.Teardown()
		if failed {
			os.Exit(1)
		}
		fmt.Println("all containers are removed")
		return
	}

	if !isValidHex(flags.Arg(0)) {
		fullRef := parseRef(flags.Arg(0)).String()
		if err := openStore().Remove(fullRef); err != nil {
			log.Fatalf("remove image failed: %v", err)
		}
		fmt.Printf("image %s is removed\n", flags.Arg(0))
	} else {
		if err := container.Remove(flags.Arg(0)); err != nil {
			log.Fatalf("remove container failed: %v", err)
		}
		fmt.Printf("container with ID %s is removed\n", flags.Arg(0))
	}
}

func isValidHex(s string) bool {
	_, err := hex.DecodeString(s)
	return err == nil
}
