package main

import (
	"log"
	"os"

	"github.com/devchux/freesync/internal/cli"
)

func main() {
	if err := cli.Run(os.Args[1:]); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}
