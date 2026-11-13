package main

import (
	"fmt"
	"log"
	"os"
)

func pruneCommand(args []string) {
	if len(args) != 0 && args[0] == "--help" {
		fmt.Fprintf(os.Stderr, "Usage: %s prune\n", os.Args[0])
		return
	}
	if err := openStore().Prune(); err != nil {
		log.Fatalf("pruning failed: %v\n", err)
	}
}
