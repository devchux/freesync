package cli

import (
	"errors"
	"flag"

	"github.com/devchux/freesync/internal/dashboard"
)

const defaultDashboardPort = 8385

func runDashboard(args []string) error {
	flags := flag.NewFlagSet("ui", flag.ContinueOnError)
	port := flags.Int("port", defaultDashboardPort, "local dashboard port")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 || *port < 0 || *port > 65535 {
		return errors.New("ui accepts only --port (0–65535)")
	}

	return dashboard.Run(*port)
}
