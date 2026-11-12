package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/ahmed0427/orca/internal/image"
	"github.com/ahmed0427/orca/internal/registry"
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
	host, namespace, repo, tag := registry.ParseImageTarget(flags.Arg(0))
	fullRef := registry.FullRef(host, namespace, repo, tag)
	err := image.VerifyImage(fullRef)
	if err != nil {
		if strings.HasPrefix(err.Error(), "image corrupted:") {
			fmt.Printf("Critical: %v\n", err)
			fmt.Printf("Run '%s rm %s' to remove it, then re-download.\n",
				os.Args[0], flags.Arg(0))
			os.Exit(1)
		} else {
			log.Fatalf("Failed to complete verification: %v\n", err)
		}
	}
	fmt.Println("Image is fine")
}
