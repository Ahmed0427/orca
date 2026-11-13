package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/ahmed0427/orca/internal/image"
)

func verifyCommand(args []string) {
	flags := flag.NewFlagSet("verify", flag.ExitOnError)
	flags.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: %s verify IMAGE\n", os.Args[0])
	}
	flags.Parse(args)
	if flags.NArg() < 1 {
		flags.Usage()
		os.Exit(1)
	}
	fullRef := parseRef(flags.Arg(0)).String()
	err := openStore().Verify(fullRef)
	if errors.Is(err, image.ErrCorrupted) {
		fmt.Printf("Critical: %v\n", err)
		fmt.Printf("Run '%s rm %s' to remove it, then re-download.\n",
			os.Args[0], flags.Arg(0))
		os.Exit(1)
	}
	if err != nil {
		log.Fatalf("Failed to complete verification: %v", err)
	}
	fmt.Println("Image is fine")
}
