package main

import (
	"fmt"
	"log"
	"os"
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
		fmt.Printf("%-35s %-10s\n", ref, HumanSize(size))
	}
}

func HumanSize(size int64) string {
	const unit = 1024
	if size < unit {
		return fmt.Sprintf("%d B", size)
	}
	div, exp := int64(unit), 0
	for n := size / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(size)/float64(div), "KMGTPE"[exp])
}
