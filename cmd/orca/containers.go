package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ahmed0427/orca/internal/container"
	"github.com/ahmed0427/orca/internal/image"
)

func containersCommand(args []string) {
	if len(args) != 0 && args[0] == "--help" {
		fmt.Fprintf(os.Stderr, "Usage: %s containers\n", os.Args[0])
		return
	}
	containers, err := container.ListContainers()
	if err != nil {
		log.Fatalf("failed to list containers: %v\n", err)
	}
	if len(containers) == 0 {
		fmt.Println("No containers found.")
		return
	}

	fmt.Printf("%-15s %-35s %-15s %-12s %s\n",
		"CONTAINER ID", "IMAGE", "COMMAND", "STATUS", "CREATED")

	for _, id := range containers {
		c, err := container.Load(id)
		if err != nil {
			log.Printf("skipping: %v", err)
			continue
		}

		command := strings.Join(c.Cmd, " ")
		if len(command) > 12 {
			command = command[:12] + "…"
		}

		status := "Up"
		path := container.Path(id)
		if image.PathExists(filepath.Join(path, "exit-code")) {
			exitCodeBytes, err := os.ReadFile(filepath.Join(path, "exit-code"))
			if err == nil {
				status = fmt.Sprintf("Exited (%s)", strings.TrimSpace(string(exitCodeBytes)))
			} else {
				status = "Exited"
			}
		}

		createdAgo := time.Since(c.CreatedAt).Truncate(time.Second).String() + " ago"

		fmt.Printf("%-15s %-35s %-15s %-12s %s\n",
			c.ID, c.Image, command, status, createdAgo)
	}
}
