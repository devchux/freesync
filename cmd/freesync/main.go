package main

import (
	"errors"
	"log"
	"os"
	"os/exec"

	"github.com/devchux/freesync/internal/cli"
)

func main() {
	if err := cli.Run(os.Args[1:]); err != nil {
		log.Print(err)
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() > 0 {
			os.Exit(exit.ExitCode())
		}
		os.Exit(1)
	}
}
