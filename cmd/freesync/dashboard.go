package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	localhttp "github.com/devchux/freesync/internal/http"
	"github.com/devchux/freesync/web"
)

func runDashboard(args []string) error {
	flags := flag.NewFlagSet("ui", flag.ContinueOnError)
	port := flags.Int("port", 8385, "local dashboard port")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 || *port < 0 || *port > 65535 {
		return errors.New("ui accepts only --port (0–65535)")
	}

	fallback := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			http.Error(w, "Dashboard unavailable. Build Freesync with make build.", http.StatusServiceUnavailable)
			return
		}
		http.NotFound(w, r)
	})
	server, err := localhttp.Listen(*port, web.Routes(fallback))
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- server.Serve() }()
	fmt.Printf("Freesync dashboard at http://%s\n", server.Addr())

	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return server.Shutdown()
	}
}
