package hosting

import (
	"context"
	"errors"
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

func Open(ctx context.Context, listen string, cfg database.Config, contents managed.Contents, token string) (*Server, error) {
	if token != "" && len(token) < 32 {
		return nil, errors.New("set FREESYNC_MANAGED_ADMIN_TOKEN to a random secret of at least 32 characters")
	}
	host, _, err := net.SplitHostPort(listen)
	if err != nil || !net.ParseIP(host).IsLoopback() {
		return nil, errors.New("--listen requires a loopback IP address and port")
	}
	listener, err := net.Listen("tcp", listen)
	if err != nil {
		return nil, err
	}
	db, err := database.Open(ctx, cfg)
	if err != nil {
		listener.Close()
		return nil, err
	}
	api := &managed.Server{DB: db, DatabaseType: cfg.Type, Contents: contents, AdminToken: token}
	handler := route.Dashboard(route.ManagedDrives, route.Managed(api))
	return &Server{api, listener, &http.Server{Addr: listen, Handler: handler, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: time.Minute}, db.Close}, nil
}

func (s *Server) Addr() string { return s.listener.Addr().String() }

func (s *Server) Run(ctx context.Context) error {
	defer s.closeDB()
	defer s.listener.Close()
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
