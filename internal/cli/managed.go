package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/devchux/freesync/internal/config"
	"github.com/devchux/freesync/internal/database"
	"github.com/devchux/freesync/internal/managed"
	"github.com/devchux/freesync/internal/route"
	"github.com/devchux/freesync/internal/service"
	"golang.org/x/term"
)

func runManagedDrive(action string, args []string) error {
	flags := flag.NewFlagSet("drive "+action, flag.ContinueOnError)
	if action == "serve" || action == "restore" {
		err := managedServer(action, flags, args)
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	endpoint := flags.String("server", "http://127.0.0.1:8484", "managed server URL")
	id := flags.String("drive", "default", "drive name")
	email := flags.String("email", "", "account email")
	var member, file, fullName string
	var writable bool
	switch action {
	case "signup":
		flags.StringVar(&fullName, "name", "", "full name")
	case "invite", "revoke":
		flags.StringVar(&member, "member", "", "member account email")
		if action == "invite" {
			flags.BoolVar(&writable, "write", false, "grant write access")
		}
	case "export", "backup":
		flags.StringVar(&file, "file", "", "destination tar archive")
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New(driveUsage)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var token string
	if action == "backup" {
		token = os.Getenv("FREESYNC_MANAGED_ADMIN_TOKEN")
		if token == "" {
			return errors.New("set FREESYNC_MANAGED_ADMIN_TOKEN for this operation")
		}
	} else {
		if *email == "" {
			return errors.New("--email is required")
		}
		password, err := managedPassword()
		if err != nil {
			return err
		}
		defer clear(password)
		authCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if action == "signup" {
			if fullName == "" {
				return errors.New("--name is required for signup")
			}
			return managed.SignUp(authCtx, *endpoint, fullName, *email, string(password))
		}
		_, token, err = managed.Login(authCtx, *endpoint, *email, string(password))
		clear(password)
		if err != nil {
			return err
		}
	}
	client, err := managed.NewClient(*endpoint, *id, token)
	if err != nil {
		return err
	}
	method := http.MethodPost
	if action == "backup" || action == "export" {
		method = http.MethodGet
		if file == "" {
			return errors.New("--file is required")
		}
	}
	params := url.Values{}
	if action == "invite" || action == "revoke" {
		if member == "" {
			return errors.New("--member is required")
		}
		params.Set("email", member)
		if writable {
			params.Set("write", "true")
		}
	}
	response, err := client.Request(ctx, method, action, params, nil)
	if err != nil {
		return err
	}
	defer response.Close()
	if file == "" {
		_, err := io.Copy(os.Stdout, response)
		return err
	}
	destination, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(destination, response)
	if err := errors.Join(copyErr, destination.Close()); err != nil {
		return errors.Join(err, os.Remove(file))
	}
	return nil
}

func managedServer(action string, flags *flag.FlagSet, args []string) error {
	dbType := flags.String("db-type", database.SQLite, "database type (sqlite, postgres, or mysql)")
	dbPath := flags.String("db", "", "SQLite file path or database connection string")
	storageFile := flags.String("storage", "", "storage settings file, defaults to storage.json")
	var listen, archive string
	if action == "serve" {
		flags.StringVar(&listen, "listen", "127.0.0.1:8484", "loopback address for the server")
	} else {
		flags.StringVar(&archive, "file", "", "server backup tar archive")
	}
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New(driveUsage)
	}
	settingsFile, err := config.SettingsPath()
	if err != nil {
		return err
	}
	backend, err := database.ParseType(*dbType)
	if err != nil {
		return err
	}
	if *dbPath == "" && backend == database.SQLite {
		*dbPath = filepath.Join(filepath.Dir(settingsFile), "managed.sqlite")
	}
	dbConfig := database.Config{Type: backend, Address: *dbPath}
	if *storageFile == "" {
		*storageFile = filepath.Join(filepath.Dir(settingsFile), "storage.json")
	}
	cfg, err := config.LoadStorageSettings(*storageFile)
	if err != nil {
		return err
	}
	cfg, err = config.LoadStorageSigner(cfg)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	contents, err := service.NewStorage(ctx, cfg.StorageConfig)
	if err != nil {
		return err
	}
	if action == "restore" {
		if archive == "" {
			return errors.New("--file is required")
		}
		file, err := os.Open(archive)
		if err != nil {
			return err
		}
		defer file.Close()
		return managed.Restore(ctx, dbConfig, contents, file)
	}
	token := os.Getenv("FREESYNC_MANAGED_ADMIN_TOKEN")
	if token != "" && len(token) < 32 {
		return errors.New("set FREESYNC_MANAGED_ADMIN_TOKEN to a random secret of at least 32 characters")
	}
	host, _, err := net.SplitHostPort(listen)
	if err != nil || !net.ParseIP(host).IsLoopback() {
		return errors.New("--listen requires a loopback IP address and port")
	}
	db, err := database.Open(ctx, dbConfig)
	if err != nil {
		return err
	}
	defer db.Close()
	managedServer := &managed.Server{DB: db, DatabaseType: backend, Contents: contents, AdminToken: token}
	handler := route.Dashboard(route.ManagedDrives, route.Managed(managedServer))
	server := &http.Server{Addr: listen, Handler: handler, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second}
	listener, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	defer listener.Close()
	fmt.Fprintf(os.Stderr, "Serving managed drives on %s\n", listener.Addr())
	maintenanceCtx, cancelMaintenance := context.WithCancel(ctx)
	maintenanceDone := make(chan struct{})
	go func() {
		defer close(maintenanceDone)
		managedServer.MaintainHistory(maintenanceCtx)
	}()
	defer func() {
		cancelMaintenance()
		<-maintenanceDone
	}()
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			return errors.Join(err, server.Close())
		}
		return nil
	}
}

func managedPassword() ([]byte, error) {
	if password, ok := os.LookupEnv("FREESYNC_MANAGED_PASSWORD"); ok {
		return []byte(password), nil
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return nil, errors.New("sign in from a terminal or set FREESYNC_MANAGED_PASSWORD")
	}
	fmt.Fprint(os.Stderr, "Password: ")
	password, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	return password, err
}
