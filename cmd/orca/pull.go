package main

import (
	"flag"
	"fmt"
	"log"
	"os"
)

func pullCommand(args []string) {
	flags := flag.NewFlagSet("pull", flag.ExitOnError)
	flags.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: %s pull IMAGE\n", os.Args[0])
	}
	flags.Parse(args)
	if flags.NArg() < 1 {
		flags.Usage()
		os.Exit(1)
	}
	if err := openStore().Pull(parseRef(flags.Arg(0))); err != nil {
		log.Fatalf("pull failed: %v", err)
	}
}
