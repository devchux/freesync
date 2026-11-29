package hosting

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/devchux/freesync/internal/database"
	"github.com/devchux/freesync/internal/managed"
	"github.com/devchux/freesync/internal/route"
)

type Server struct {
	API      *managed.Server
	listener net.Listener
	http     *http.Server
	closeDB  func() error
}

// ErrListen identifies a failure to bind the local server port.
var ErrListen = errors.New("listen for managed drives")

func Open(ctx context.Context, listen string, cfg database.Config, contents managed.Contents) (*Server, error) {
	host, _, err := net.SplitHostPort(listen)
	if err != nil || !net.ParseIP(host).IsLoopback() {
		return nil, errors.New("--listen requires a loopback IP address and port")
	}
	listener, err := net.Listen("tcp", listen)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrListen, err)
	}
	db, err := database.Open(ctx, cfg)
	if err != nil {
		listener.Close()
		return nil, err
	}
	api := &managed.Server{DB: db, DatabaseType: cfg.Type, Contents: contents}
	handler := route.Dashboard(route.ManagedDrives, route.Managed(api))
	return &Server{api, listener, &http.Server{Addr: listen, Handler: handler, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: time.Minute}, db.Close}, nil
}

func (s *Server) Addr() string { return s.listener.Addr().String() }

// Close releases a listener and database before Run has started.
func (s *Server) Close() error {
	return errors.Join(s.listener.Close(), s.closeDB())
}

func (s *Server) Run(ctx context.Context) error {
	defer s.Close()
	maintenance, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.API.MaintainHistory(maintenance)
	}()
	defer func() { cancel(); <-done }()
	served := make(chan error, 1)
	go func() { served <- s.http.Serve(s.listener) }()
	select {
	case err := <-served:
		return err
	case <-ctx.Done():
		stop, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := s.http.Shutdown(stop); err != nil {
			return errors.Join(err, s.http.Close())
		}
		return nil
	}
}
