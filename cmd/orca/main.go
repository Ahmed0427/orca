package main

import (
	"fmt"
	"log"
	"os"

	"github.com/ahmed0427/orca/internal/container"
	"github.com/ahmed0427/orca/internal/image"
	"github.com/ahmed0427/orca/internal/registry"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	cmd := os.Args[1]

	// internal sentinel commands
	switch cmd {
	case container.SentinelInit:
		if len(os.Args) < 3 {
			log.Fatal("_init_ requires container id")
		}
		if err := container.Init(os.Args[2]); err != nil {
			log.Printf("_init_ failed: %v", err)
			os.Exit(1)
		}
		return
	case container.SentinelShim:
		if len(os.Args) < 3 {
			log.Fatal("_shim_ requires container id")
		}
		if err := container.RunShim(os.Args[2]); err != nil {
			log.Printf("_shim_ failed: %v", err)
			os.Exit(1)
		}
		return
	}

	switch cmd {
	case "run":
		runCommand(os.Args[2:])
	case "exec":
		execCommand(os.Args[2:])
	case "pull":
		pullCommand(os.Args[2:])
	case "rm":
		rmCommand(os.Args[2:])
	case "stop":
		stopCommand(os.Args[2:])
	case "logs":
		logsCommand(os.Args[2:])
	case "verify":
		verifyCommand(os.Args[2:])
	case "images":
		imagesCommand(os.Args[2:])
	case "containers":
		containersCommand(os.Args[2:])
	case "prune":
		pruneCommand(os.Args[2:])
	case "help", "--help", "-h":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", cmd)
		printUsage()
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Fprintf(os.Stderr, "Usage: orca <command> [args...]\n\n")
	fmt.Fprintf(os.Stderr, "Commands:\n")
	fmt.Fprintf(os.Stderr, "  run        Run a command in a new container\n")
	fmt.Fprintf(os.Stderr, "  exec       Run a command in a running container\n")
	fmt.Fprintf(os.Stderr, "  pull       Pull an image from a registry\n")
	fmt.Fprintf(os.Stderr, "  rm         Remove an image tag or container\n")
	fmt.Fprintf(os.Stderr, "  stop       Stop a running container\n")
	fmt.Fprintf(os.Stderr, "  logs       Print a detached container's output\n")
	fmt.Fprintf(os.Stderr, "  verify     Verify structural integrity of an image\n")
	fmt.Fprintf(os.Stderr, "  images     List downloaded image tags\n")
	fmt.Fprintf(os.Stderr, "  containers List containers\n")
	fmt.Fprintf(os.Stderr, "  prune      Remove unused image layers and blobs\n")
	fmt.Fprintf(os.Stderr, "\nRun 'orca <command> --help' for more information on a command.\n")
}

func parseRef(s string) registry.Reference {
	ref, err := registry.ParseReference(s)
	if err != nil {
		log.Fatal(err)
	}
	return ref
}

func openStore() *image.Store {
	s, err := image.OpenStore("/var/orca")
	if err != nil {
		log.Fatalf("initialization failed: %v", err)
	}
	return s
}
