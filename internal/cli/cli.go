package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/devchux/freesync/internal/config"
	"github.com/devchux/freesync/internal/daemon"
)

func start(cfg config.Settings, port int, interval time.Duration, save func() error) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return daemon.Run(ctx, cfg.Folder, port, interval, cfg.Database, save)
}

const (
	usage           = "Usage: freesync [setup | run [--port PORT] -- COMMAND [ARGS...] | drive COMMAND | ui [--port PORT] | daemon --folder PATH [--db-type TYPE] [--db ADDRESS]]"
	defaultPort     = 8384
	defaultInterval = 30 * time.Second
)

func Run(args []string) error {
	switch {
	case len(args) == 0:
		return runSetup(false)
	case len(args) == 1 && args[0] == "setup":
		return runSetup(true)
	case len(args) == 1 && (args[0] == "--help" || args[0] == "-h"):
		fmt.Println(usage)
		return nil
	case args[0] == "run":
		return runOperation(args[1:])
	case args[0] == "drive":
		return runDrive(args[1:])
	case args[0] == "ui":
		return runDashboard(args[1:])
	case args[0] == "daemon":
		return runDaemon(args[1:])
	default:
		return errors.New(usage)
	}
}
