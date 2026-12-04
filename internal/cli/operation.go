package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

func runOperation(args []string) error {
	flags := flag.NewFlagSet("run", flag.ContinueOnError)
	port := flags.Int("port", defaultDashboardPort, "local dashboard port")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "Usage: freesync run [--port PORT] -- COMMAND [ARGS...]")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	command := flags.Args()
	if len(command) == 0 || *port < 1 || *port > 65535 {
		flags.Usage()
		return errors.New("run requires a command and a dashboard port between 1 and 65535")
	}

	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cmd := exec.CommandContext(ctx, command[0], command[1:]...)
	if cmd.Err != nil {
		return cmd.Err
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr

	origin := fmt.Sprintf("http://127.0.0.1:%d", *port)
	client := http.Client{
		Timeout: 15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	post := func(path string, input any, status int) (*http.Response, error) {
		body, err := json.Marshal(input)
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequest(http.MethodPost, origin+path, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", origin)
		response, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		if response.StatusCode != status {
			defer response.Body.Close()
			message, _ := io.ReadAll(io.LimitReader(response.Body, 1024))
			return nil, fmt.Errorf("FreeSync dashboard returned %s: %s", response.Status, strings.TrimSpace(string(message)))
		}
		return response, nil
	}
	response, err := post("/api/local/activity", struct {
		WorkingDirectory string
		Program          string
	}{cwd, command[0]}, http.StatusAccepted)
	if err != nil {
		return fmt.Errorf("pause cloud uploads: %w", err)
	}
	var operation struct{ ID string }
	err = json.NewDecoder(response.Body).Decode(&operation)
	response.Body.Close()
	if err != nil || operation.ID == "" {
		return errors.New("the dashboard did not return the upload hold ID")
	}

	commandErr := cmd.Run()
	response, err = post("/api/local/activity/"+operation.ID+"/finish", struct {
		Success bool
	}{commandErr == nil}, http.StatusNoContent)
	if err != nil {
		return errors.Join(commandErr, fmt.Errorf("record command completion for %s: %w", operation.ID, err))
	}
	response.Body.Close()
	return commandErr
}
