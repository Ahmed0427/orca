package main

import (
	"fmt"
	"log"
	"os"

	"github.com/ahmed0427/orca/internal/image"
)

func imagesCommand(args []string) {
	if len(args) != 0 && args[0] == "--help" {
		fmt.Fprintf(os.Stderr, "Usage: %s images\n", os.Args[0])
		return
	}
	store := openStore()
	images, err := store.List()
	if err != nil {
		log.Fatalf("failed to list images: %v\n", err)
	}
	if len(images) == 0 {
		fmt.Println("No images found.")
		return
	}

	fmt.Printf("%-35s %-10s\n", "IMAGE", "DISK USAGE")
	for _, ref := range images {
		img, err := store.Get(ref)
		if err != nil {
			fmt.Printf("%-35s %-10s\n", ref, err.Error())
			continue
		}
		size, err := img.Size()
		if err != nil {
			fmt.Printf("%-35s %-10s\n", ref, err.Error())
			continue
		}
		fmt.Printf("%-35s %-10s\n", ref, image.FormatBytes(size))
	}
}
