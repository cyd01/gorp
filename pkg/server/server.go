package server

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/quic-go/quic-go/http3"

	"github.com/cyd01/gorp/pkg/backend"
	"github.com/cyd01/gorp/pkg/clientip"
	"github.com/cyd01/gorp/pkg/config"
	"github.com/cyd01/gorp/pkg/helper"
	"github.com/cyd01/gorp/pkg/httpmulti"
	"github.com/cyd01/gorp/pkg/listener"
	"github.com/cyd01/gorp/pkg/metrics"
	"github.com/cyd01/gorp/pkg/routing"
)

// Server represents a complete proxy instance.
type Server struct {
	config *config.Config
	router *routing.Router
	mocks  *listener.MockRegistry

	// Active server instances.
	httpServers         []*http.Server
	http3Servers        []*http3.Server
	httpmultiServers    []*httpmulti.Server
	tcpListeners        []net.Listener
	healthCheckBackends []*backend.Backend
	backends            []*backend.Backend

	// Graceful shutdown state.
	ctx          context.Context
	cancel       context.CancelFunc
	mu           sync.Mutex
	done         chan struct{}
	sigch        chan os.Signal
	errch        chan error
	shutdownOnce sync.Once
	stopped      bool
}

// New creates a new Server instance.
func New(cfg *config.Config, router *routing.Router) *Server {
	ctx, cancel := context.WithCancel(context.Background())
	var mocks *listener.MockRegistry
	if cfg != nil {
		mocks = listener.NewMockRegistry(cfg.Listeners)
	}
	return &Server{
		config:       cfg,
		router:       router,
		mocks:        mocks,
		httpServers:  make([]*http.Server, 0),
		http3Servers: make([]*http3.Server, 0),
		tcpListeners: make([]net.Listener, 0),
		ctx:          ctx,
		cancel:       cancel,
		done:         make(chan struct{}),
		sigch:        make(chan os.Signal, 1),
		errch:        make(chan error, 1),
	}
}

// Run starts all listeners and the administration server.
func (s *Server) Run() error {
	// Setup signal handling
	signal.Notify(s.sigch, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(s.sigch)

	for _, be := range s.healthCheckBackends {
		go be.RunHealthChecks(s.ctx)
	}

	// Start admin listener if configured
	if s.config.Admin.Enabled {
		go s.runWithRecovery("admin", func() error {
			return s.startAdminListener(
				s.config.Admin.TLS.Insecure,
				s.config.Admin.Address,
				s.config.Admin.TLS.CertFile,
				s.config.Admin.TLS.KeyFile,
				s.config.Admin.TLS.CAFile,
				s.config.Admin.TLS.CRLFile,
				s.config.Admin.TLS.OCSPURL,
				s.config.Admin.TLS.MinVersion,
				s.config.Admin.TLS.KeyPassphrase,
			)
		})
	}

	// Start proxy listeners
	if err := s.startListeners(); err != nil {
		return err
	}

	// Wait for shutdown signal or critical error
	go s.waitForShutdown()

	s.markReady()

	// Block until shutdown is complete
	select {
	case <-s.done:
		log.Println("Server stopped")
		return nil
	case err := <-s.errch:
		log.Printf("Critical error occurred: %v\n", err)
		s.initiateCriticalShutdown()
		return err
	}
}

// initiateCriticalShutdown initiates shutdown after a critical error.
func (s *Server) initiateCriticalShutdown() {
	s.cancel()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	log.Println("Initiating emergency graceful shutdown...")
	s.Shutdown(ctx)
}

// runWithRecovery executes a function and handles panics and errors.
func (s *Server) runWithRecovery(name string, fn func() error) {
	defer func() {
		if r := recover(); r != nil {
			err := fmt.Errorf("%s listener panic: %v", name, r)
			log.Printf("ERROR: %v\n", err)
			select {
			case s.errch <- err:
			default:
			}
			s.initiateCriticalShutdown()
		}
	}()

	if err := fn(); err != nil {
		log.Printf("ERROR: %s listener failed: %v\n", name, err)
		select {
		case s.errch <- fmt.Errorf("%s listener error: %w", name, err):
		default:
		}
		s.initiateCriticalShutdown()
	}
}

func (s *Server) waitForShutdown() {
	select {
	case <-s.done:
		return
	case sig := <-s.sigch:
		log.Printf("Received signal: %v\n", sig)
	}

	// Signal context cancellation
	s.cancel()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	log.Println("Initiating graceful shutdown...")
	s.Shutdown(ctx)
}

// Shutdown gracefully stops all servers
func (s *Server) Shutdown(ctx context.Context) {
	s.shutdownOnce.Do(func() {
		s.cancel()
		s.mu.Lock()
		defer s.mu.Unlock()
		s.stopped = true
		helper.Ready.SetReady(false)

		var wg sync.WaitGroup

		// Shutdown HTTP servers
		for _, srv := range s.httpServers {
			wg.Add(1)
			go func(srv *http.Server) {
				defer wg.Done()
				log.Printf("Shutdown for HTTP server at '%s'\n", srv.Addr)
				if err := srv.Shutdown(ctx); err != nil {
					log.Printf("HTTP server shutdown error: %v\n", err)
				}
			}(srv)
		}

		// Shutdown HTTP Multi servers
		for _, srv := range s.httpmultiServers {
			wg.Add(1)
			go func(srv *httpmulti.Server) {
				defer wg.Done()
				log.Printf("Shutdown for HTTP multi server at '%s'\n", srv.Addr)
				if err := srv.Shutdown(ctx); err != nil {
					log.Printf("HTTP multi server shutdown error: %v\n", err)
				}
			}(srv)
		}

		// Shutdown HTTP/3 servers
		for _, srv := range s.http3Servers {
			wg.Add(1)
			go func(srv *http3.Server) {
				defer wg.Done()
				log.Printf("Shutdown for HTTP/3 server at '%s'\n", srv.Addr)
				if err := srv.Close(); err != nil {
					log.Printf("HTTP/3 server shutdown error: %v\n", err)
				}
			}(srv)
		}

		// Close TCP listeners
		for _, ln := range s.tcpListeners {
			wg.Add(1)
			go func(ln net.Listener) {
				defer wg.Done()
				if err := ln.Close(); err != nil {
					log.Printf("TCP listener close error: %v\n", err)
				}
			}(ln)
		}

		wg.Wait()
		close(s.done)
	})
}

func (s *Server) markReady() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.stopped {
		helper.Ready.SetReady(true)
	}
}

func (s *Server) startAdminListener(insecure bool, address, cert, key, ca, crl, ocspURL, minVersion, keyPassphrase string) error {
	srv, err := listener.NewAdminServerWithBackendsAndMocksAndKeyPassphrase(insecure, address, cert, key, keyPassphrase, ca, crl, ocspURL, s.config, s.Shutdown, s.backends, s.mocks, minVersion)
	if err != nil {
		return err
	}
	middlewares, err := buildMiddlewareForListener(s.config.Admin.Middlewares)
	if err != nil {
		return fmt.Errorf("admin listener: %w", err)
	}
	srv.Handler = routing.ChainMiddleware(srv.Handler, middlewares...)
	if !s.registerHTTPServer(srv) {
		return nil
	}
	if cert != "" && key != "" {
		log.Printf("Admin HTTPS listener started on %s\n", address)
		err = srv.ListenAndServeTLS(cert, key)
	} else {
		log.Printf("Admin HTTP listener started on %s\n", address)
		err = srv.ListenAndServe()
	}
	if err == http.ErrServerClosed {
		return nil
	}
	return err
}

func (s *Server) registerHTTPServer(srv *http.Server) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		_ = srv.Close()
		return false
	}
	s.httpServers = append(s.httpServers, srv)
	return true
}

func (s *Server) registerHTTP3Server(srv *http3.Server) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		_ = srv.Close()
		return false
	}
	s.http3Servers = append(s.http3Servers, srv)
	return true
}

func (s *Server) registerHTTPMultiServer(srv *httpmulti.Server) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		_ = srv.Shutdown(context.Background())
		return false
	}
	s.httpmultiServers = append(s.httpmultiServers, srv)
	return true
}

func (s *Server) registerTCPListener(ln net.Listener) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		_ = ln.Close()
		return false
	}
	s.tcpListeners = append(s.tcpListeners, ln)
	return true
}

func (s *Server) startListeners() error {
	for _, l := range s.config.Listeners {
		l := l // Capture for goroutine
		switch l.Type {
		case "mock":
			go s.runWithRecovery(fmt.Sprintf("mock '%s'", l.Name), func() error {
				return s.startMockListener(l)
			})

		case "mocksrv":
			go s.runWithRecovery(fmt.Sprintf("mocksrv '%s'", l.Name), func() error {
				return s.startMockSrvListener(l)
			})

		case "https":
			go s.runWithRecovery(fmt.Sprintf("HTTPS '%s'", l.Name), func() error {
				return s.startHTTPSListener(l)
			})

		case "unix":
			go s.runWithRecovery(fmt.Sprintf("Unix HTTP '%s'", l.Name), func() error {
				return s.startUnixListener(l)
			})

		case "unix_tcp":
			go s.runWithRecovery(fmt.Sprintf("Unix TCP '%s'", l.Name), func() error {
				return s.startUnixTCPListener(l)
			})

		case "dynamic":
			go s.runWithRecovery(fmt.Sprintf("dynamic HTTPS '%s'", l.Name), func() error {
				return s.startDynamicHTTPSListener(l)
			})

		case "proxy":
			go s.runWithRecovery(fmt.Sprintf("proxy '%s'", l.Name), func() error {
				return s.startProxyListener(l)
			})

		case "proxy_tls":
			go s.runWithRecovery(fmt.Sprintf("TLS proxy '%s'", l.Name), func() error {
				return s.startProxyTLSListener(l)
			})

		case "mitm":
			go s.runWithRecovery(fmt.Sprintf("MITM proxy '%s'", l.Name), func() error {
				return s.startMITMProxyListener(l)
			})

		case "socks5":
			go s.runWithRecovery(fmt.Sprintf("SOCKS5 '%s'", l.Name), func() error {
				return s.startSOCKS5Listener(l)
			})

		case "http3":
			go s.runWithRecovery(fmt.Sprintf("HTTP/3 '%s'", l.Name), func() error {
				return s.startHTTP3Listener(l)
			})

		case "httpmulti", "multi":
			go s.runWithRecovery(fmt.Sprintf("HTTP multi '%s'", l.Name), func() error {
				return s.startHTTPMultiListener(l)
			})

		case "tcp":
			go s.runWithRecovery(fmt.Sprintf("TCP '%s'", l.Name), func() error {
				return s.startTCPListener(l)
			})

		default:
			go s.runWithRecovery(fmt.Sprintf("HTTP '%s'", l.Name), func() error {
				return s.startHTTPListener(l)
			})
		}
	}

	return nil
}

type connectionLimiter struct {
	next   http.Handler
	limit  int64
	name   string
	active atomic.Int64
}

func newConnectionLimiter(next http.Handler, limit int64, name string) http.Handler {
	return &connectionLimiter{next: next, limit: limit, name: name}
}

func (l *connectionLimiter) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if l.limit <= 0 {
		l.next.ServeHTTP(w, r)
		return
	}
	for {
		current := l.active.Load()
		if current >= l.limit {
			http.Error(w, "listener is at capacity", http.StatusServiceUnavailable)
			return
		}
		if l.active.CompareAndSwap(current, current+1) {
			break
		}
	}
	defer l.active.Add(-1)
	l.next.ServeHTTP(w, r)
}

type requestBodyLimiter struct {
	next  http.Handler
	limit int64
}

func newRequestBodyLimiter(next http.Handler, limit int64) http.Handler {
	if limit <= 0 {
		return next
	}
	return &requestBodyLimiter{next: next, limit: limit}
}

func (l *requestBodyLimiter) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if l.limit <= 0 || r == nil || r.Body == nil {
		l.next.ServeHTTP(w, r)
		return
	}
	if r.ContentLength > l.limit {
		http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, l.limit)
	l.next.ServeHTTP(w, r)
}

type limitedListener struct {
	net.Listener
	limit  int64
	active atomic.Int64
}

func newLimitedListener(ln net.Listener, limit int64) net.Listener {
	if limit <= 0 {
		return ln
	}
	return &limitedListener{Listener: ln, limit: limit}
}

func (l *limitedListener) Accept() (net.Conn, error) {
	for {
		current := l.active.Load()
		if current >= l.limit {
			return nil, errors.New("listener max_connections reached")
		}
		if l.active.CompareAndSwap(current, current+1) {
			break
		}
	}
	conn, err := l.Listener.Accept()
	if err != nil {
		l.active.Add(-1)
		return nil, err
	}
	return &limitedConn{Conn: conn, onClose: func() { l.active.Add(-1) }}, nil
}

func (l *limitedListener) TLSConfig() (*tls.Config, bool) {
	provider, ok := l.Listener.(interface{ TLSConfig() (*tls.Config, bool) })
	if !ok {
		return nil, false
	}
	return provider.TLSConfig()
}

type limitedConn struct {
	net.Conn
	onClose func()
}

func (c *limitedConn) Close() error {
	err := c.Conn.Close()
	if c.onClose != nil {
		c.onClose()
	}
	return err
}

func (s *Server) buildListenerHandler(l config.Listener) (http.Handler, error) {
	handler := routing.NewEndpointHandler(s.router, l.Name)
	if len(l.Middlewares) > 0 {
		// Add middleware for this specific listener.
		middlewares, err := buildMiddlewareForListener(l.Middlewares)
		if err != nil {
			return nil, fmt.Errorf("listener '%s': %w", l.Name, err)
		}
		handler = routing.ChainMiddleware(handler, middlewares...)
	}
	handler = newRequestBodyLimiter(handler, l.MaxRequestBodySize)
	handler = newConnectionLimiter(handler, l.MaxConnections, l.Name)
	handler = metrics.InstrumentHandler(l.Name, l.Type, handler)
	resolver, err := clientip.NewResolver(l.TrustedProxies)
	if err != nil {
		return nil, fmt.Errorf("listener '%s': %w", l.Name, err)
	}
	return resolver.Wrap(handler), nil
}

func (s *Server) startHTTPListener(l config.Listener) error {
	handler, err := s.buildListenerHandler(l)
	if err != nil {
		return err
	}
	return s.startHTTPHandlerListener(l, handler, "HTTP")
}

func (s *Server) startMockListener(l config.Listener) error {
	handler, err := s.buildMockListenerHandler(l)
	if err != nil {
		return err
	}
	if l.TLS.CertFile != "" && l.TLS.KeyFile != "" {
		return s.startHTTPSHandlerListener(l, handler, "Mock HTTPS")
	}
	return s.startHTTPHandlerListener(l, handler, "Mock HTTP")
}

func (s *Server) startMockSrvListener(l config.Listener) error {
	handler, err := s.buildMockSrvListenerHandler(l)
	if err != nil {
		return err
	}
	if l.TLS.CertFile != "" && l.TLS.KeyFile != "" {
		return s.startHTTPSHandlerListener(l, handler, "Mocksrv HTTPS")
	}
	return s.startHTTPHandlerListener(l, handler, "Mocksrv HTTP")
}

func (s *Server) buildMockListenerHandler(l config.Listener) (http.Handler, error) {
	return s.buildMockHandler(l)
}

func (s *Server) buildMockSrvListenerHandler(l config.Listener) (http.Handler, error) {
	return s.buildMockHandler(l)
}

func (s *Server) buildMockHandler(l config.Listener) (http.Handler, error) {
	handler := s.mocks.Handler(l.Name)
	if len(l.Middlewares) > 0 {
		middlewares, err := buildMiddlewareForListener(l.Middlewares)
		if err != nil {
			return nil, fmt.Errorf("listener '%s': %w", l.Name, err)
		}
		handler = routing.ChainMiddleware(handler, middlewares...)
	}
	handler = newRequestBodyLimiter(handler, l.MaxRequestBodySize)
	handler = newConnectionLimiter(handler, l.MaxConnections, l.Name)
	handler = metrics.InstrumentHandler(l.Name, l.Type, handler)
	resolver, err := clientip.NewResolver(l.TrustedProxies)
	if err != nil {
		return nil, fmt.Errorf("listener '%s': %w", l.Name, err)
	}
	handler = resolver.Wrap(handler)
	return handler, nil
}

func (s *Server) startHTTPHandlerListener(l config.Listener, handler http.Handler, listenerType string) error {
	srv := listener.NewHTTPServer(l.Address, handler)
	if readHeaderTimeout, err := time.ParseDuration(l.ReadHeaderTimeout); err == nil && readHeaderTimeout > 0 {
		srv.ReadHeaderTimeout = readHeaderTimeout
	}
	if writeTimeout, err := time.ParseDuration(l.WriteTimeout); err == nil && writeTimeout > 0 {
		srv.WriteTimeout = writeTimeout
	}
	if idleTimeout, err := time.ParseDuration(l.IdleTimeout); err == nil && idleTimeout > 0 {
		srv.IdleTimeout = idleTimeout
	}
	if !s.registerHTTPServer(srv) {
		return nil
	}
	log.Printf("%s listener '%s' started on '%s'\n", listenerType, l.Name, l.Address)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		return fmt.Errorf("%s server '%s' error: %w", listenerType, l.Name, err)
	}
	return nil
}

func (s *Server) startUnixListener(l config.Listener) error {
	handler, err := s.buildListenerHandler(l)
	if err != nil {
		return err
	}
	ln, err := listener.NewUnixListener(l.Address)
	if err != nil {
		return err
	}
	srv := &http.Server{Addr: l.Address, Handler: handler}
	if readHeaderTimeout, err := time.ParseDuration(l.ReadHeaderTimeout); err == nil && readHeaderTimeout > 0 {
		srv.ReadHeaderTimeout = readHeaderTimeout
	}
	if writeTimeout, err := time.ParseDuration(l.WriteTimeout); err == nil && writeTimeout > 0 {
		srv.WriteTimeout = writeTimeout
	}
	if idleTimeout, err := time.ParseDuration(l.IdleTimeout); err == nil && idleTimeout > 0 {
		srv.IdleTimeout = idleTimeout
	}
	if !s.registerHTTPServer(srv) {
		_ = ln.Close()
		return nil
	}
	log.Printf("Unix HTTP listener '%s' started on '%s'\n", l.Name, l.Address)
	err = srv.Serve(ln)
	_ = ln.Close()
	if err != nil && err != http.ErrServerClosed {
		return fmt.Errorf("Unix HTTP server '%s' error: %w", l.Name, err)
	}
	return nil
}

func (s *Server) startHTTPSListener(l config.Listener) error {
	handler, err := s.buildListenerHandler(l)
	if err != nil {
		return err
	}
	return s.startHTTPSHandlerListener(l, handler, "HTTPS")
}

func (s *Server) startHTTPSHandlerListener(l config.Listener, handler http.Handler, listenerType string) error {
	srv, err := listener.NewHTTPSServerWithKeyPassphrase(
		l.Address,
		l.TLS.Insecure,
		l.TLS.CertFile,
		l.TLS.KeyFile,
		l.TLS.KeyPassphrase,
		l.TLS.CAFile,
		l.TLS.CRLFile,
		l.TLS.OCSPURL,
		handler,
		l.TLS.MinVersion,
	)
	if err != nil {
		return fmt.Errorf("failed to create %s server '%s': %w", listenerType, l.Name, err)
	}
	if readHeaderTimeout, err := time.ParseDuration(l.ReadHeaderTimeout); err == nil && readHeaderTimeout > 0 {
		srv.ReadHeaderTimeout = readHeaderTimeout
	}
	if writeTimeout, err := time.ParseDuration(l.WriteTimeout); err == nil && writeTimeout > 0 {
		srv.WriteTimeout = writeTimeout
	}
	if idleTimeout, err := time.ParseDuration(l.IdleTimeout); err == nil && idleTimeout > 0 {
		srv.IdleTimeout = idleTimeout
	}
	if !s.registerHTTPServer(srv) {
		return nil
	}
	log.Printf("%s listener '%s' started on %s\n", listenerType, l.Name, l.Address)
	if err := srv.ListenAndServeTLS("", ""); err != nil && err != http.ErrServerClosed {
		return fmt.Errorf("%s server '%s' error: %w", listenerType, l.Name, err)
	}
	return nil
}

func (s *Server) startDynamicHTTPSListener(l config.Listener) error {
	handler, err := s.buildListenerHandler(l)
	if err != nil {
		return err
	}
	srv, err := listener.NewDynamicHTTPSServerWithClientCA(
		l.Address,
		l.TLS.Insecure,
		l.TLS.CertFile,
		l.TLS.KeyFile,
		l.TLS.KeyPassphrase,
		l.TLS.CAFile,
		handler,
		l.TLS.MinVersion,
	)
	if err != nil {
		return fmt.Errorf("failed to create dynamic HTTPS server '%s': %w", l.Name, err)
	}
	if readHeaderTimeout, err := time.ParseDuration(l.ReadHeaderTimeout); err == nil && readHeaderTimeout > 0 {
		srv.ReadHeaderTimeout = readHeaderTimeout
	}
	if writeTimeout, err := time.ParseDuration(l.WriteTimeout); err == nil && writeTimeout > 0 {
		srv.WriteTimeout = writeTimeout
	}
	if idleTimeout, err := time.ParseDuration(l.IdleTimeout); err == nil && idleTimeout > 0 {
		srv.IdleTimeout = idleTimeout
	}
	if !s.registerHTTPServer(srv) {
		return nil
	}
	log.Printf("Dynamic HTTPS listener '%s' started on %s\n", l.Name, l.Address)
	if err := srv.ListenAndServeTLS("", ""); err != nil && err != http.ErrServerClosed {
		return fmt.Errorf("dynamic HTTPS server '%s' error: %w", l.Name, err)
	}
	return nil
}

func (s *Server) startProxyListener(l config.Listener) error {
	var cascade *listener.CascadeProxy
	if l.Proxy != nil {
		cascade = &listener.CascadeProxy{
			URL: l.Proxy.URL, Username: l.Proxy.Username, Password: l.Proxy.Password,
			Hosts: l.Proxy.Hosts, NoProxy: l.Proxy.NoProxy,
		}
	}
	handler, err := listener.NewProxyHandlerWithProxyAndLimits(
		30*time.Second, l.Log, l.Users, cascade,
		l.MaxRequestBodySize, l.MaxStreamBytes,
		listener.ProxyUpstreamTLS{Insecure: l.UpstreamTLS.Insecure, CAFile: l.UpstreamTLS.CAFile},
	)
	if err != nil {
		return fmt.Errorf("failed to configure proxy cascade for '%s': %w", l.Name, err)
	}
	srv := &http.Server{
		Addr:    l.Address,
		Handler: handler,
	}
	if readHeaderTimeout, err := time.ParseDuration(l.ReadHeaderTimeout); err == nil && readHeaderTimeout > 0 {
		srv.ReadHeaderTimeout = readHeaderTimeout
	}
	if !s.registerHTTPServer(srv) {
		return nil
	}
	log.Printf("Proxy listener '%s' started on '%s'\n", l.Name, l.Address)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		return fmt.Errorf("proxy server '%s' error: %w", l.Name, err)
	}
	return nil
}

func (s *Server) startProxyTLSListener(l config.Listener) error {
	var cascade *listener.CascadeProxy
	if l.Proxy != nil {
		cascade = &listener.CascadeProxy{
			URL: l.Proxy.URL, Username: l.Proxy.Username, Password: l.Proxy.Password,
			Hosts: l.Proxy.Hosts, NoProxy: l.Proxy.NoProxy,
		}
	}
	srv, err := listener.NewProxyTLSServerWithProxyAndKeyPassphraseAndLimitsAndUpstreamTLS(
		l.Address,
		l.TLS.Insecure,
		l.TLS.CertFile,
		l.TLS.KeyFile,
		l.TLS.KeyPassphrase,
		30*time.Second,
		l.Log,
		l.Users,
		cascade,
		l.MaxRequestBodySize,
		l.MaxStreamBytes,
		listener.ProxyUpstreamTLS{Insecure: l.UpstreamTLS.Insecure, CAFile: l.UpstreamTLS.CAFile},
		l.TLS.MinVersion,
	)
	if err != nil {
		return fmt.Errorf("failed to create TLS proxy server '%s': %w", l.Name, err)
	}
	if readHeaderTimeout, err := time.ParseDuration(l.ReadHeaderTimeout); err == nil && readHeaderTimeout > 0 {
		srv.ReadHeaderTimeout = readHeaderTimeout
	}
	if !s.registerHTTPServer(srv) {
		return nil
	}
	log.Printf("TLS proxy listener '%s' started on '%s'\n", l.Name, l.Address)
	if err := srv.ListenAndServeTLS("", ""); err != nil && err != http.ErrServerClosed {
		return fmt.Errorf("TLS proxy server '%s' error: %w", l.Name, err)
	}
	return nil
}

func (s *Server) startMITMProxyListener(l config.Listener) error {
	var cascade *listener.CascadeProxy
	if l.Proxy != nil {
		cascade = &listener.CascadeProxy{
			URL: l.Proxy.URL, Username: l.Proxy.Username, Password: l.Proxy.Password,
			Hosts: l.Proxy.Hosts, NoProxy: l.Proxy.NoProxy,
		}
	}
	tlsConfig, err := helper.BuildDynamicTLSConfig(
		l.TLS.Insecure,
		l.TLS.CertFile,
		l.TLS.KeyFile,
		l.TLS.KeyPassphrase,
		l.TLS.MinVersion,
	)
	if err != nil {
		return fmt.Errorf("failed to configure MITM CA for '%s': %w", l.Name, err)
	}
	middlewares, err := buildMiddlewareForListener(l.Middlewares)
	if err != nil {
		return fmt.Errorf("listener '%s': %w", l.Name, err)
	}
	applyMiddleware := func(next http.Handler) http.Handler {
		return routing.ChainMiddleware(next, middlewares...)
	}
	timeouts := listener.MITMProxyTimeouts{
		ReadHeaderTimeout: parseDurationOrDefault(l.ReadHeaderTimeout, 0),
		WriteTimeout:      parseDurationOrDefault(l.WriteTimeout, 0),
		IdleTimeout:       parseDurationOrDefault(l.IdleTimeout, 0),
	}
	handler, err := listener.NewMITMProxyHandler(
		30*time.Second,
		l.Log,
		l.Users,
		cascade,
		l.MaxRequestBodySize,
		tlsConfig,
		applyMiddleware,
		timeouts,
		listener.ProxyUpstreamTLS{Insecure: l.UpstreamTLS.Insecure, CAFile: l.UpstreamTLS.CAFile},
	)
	if err != nil {
		return fmt.Errorf("failed to configure MITM proxy '%s': %w", l.Name, err)
	}
	srv := &http.Server{Addr: l.Address, Handler: handler}
	if readHeaderTimeout, err := time.ParseDuration(l.ReadHeaderTimeout); err == nil && readHeaderTimeout > 0 {
		srv.ReadHeaderTimeout = readHeaderTimeout
	}
	if writeTimeout, err := time.ParseDuration(l.WriteTimeout); err == nil && writeTimeout > 0 {
		srv.WriteTimeout = writeTimeout
	}
	if idleTimeout, err := time.ParseDuration(l.IdleTimeout); err == nil && idleTimeout > 0 {
		srv.IdleTimeout = idleTimeout
	}
	if !s.registerHTTPServer(srv) {
		return nil
	}
	log.Printf("MITM proxy listener '%s' started on '%s'\n", l.Name, l.Address)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		return fmt.Errorf("MITM proxy server '%s' error: %w", l.Name, err)
	}
	return nil
}

func (s *Server) startSOCKS5Listener(l config.Listener) error {
	ln, err := net.Listen("tcp", l.Address)
	if err != nil {
		return fmt.Errorf("listen for SOCKS5 server '%s': %w", l.Name, err)
	}
	if !s.registerTCPListener(ln) {
		return nil
	}
	log.Printf("SOCKS5 listener '%s' started on '%s'\n", l.Name, l.Address)
	if err := listener.HandleSOCKS5WithStreamLimit(s.ctx, ln, 30*time.Second, l.Log, l.Users, l.MaxStreamBytes); err != nil && err != context.Canceled {
		return fmt.Errorf("SOCKS5 server '%s' error: %w", l.Name, err)
	}
	return nil
}

func (s *Server) startHTTP3Listener(l config.Listener) error {
	handler, err := s.buildListenerHandler(l)
	if err != nil {
		return err
	}

	srv, err := listener.NewHTTP3ServerWithKeyPassphrase(
		l.Address,
		l.TLS.Insecure,
		l.TLS.CertFile,
		l.TLS.KeyFile,
		l.TLS.KeyPassphrase,
		l.TLS.CAFile,
		l.TLS.CRLFile,
		l.TLS.OCSPURL,
		handler,
		l.TLS.MinVersion,
	)
	if err != nil {
		return fmt.Errorf("failed to create HTTP/3 server '%s': %w", l.Name, err)
	}
	if !s.registerHTTP3Server(srv) {
		return nil
	}
	log.Printf("HTTP/3 listener '%s' started on %s\n", l.Name, l.Address)
	if err := srv.ListenAndServe(); err != nil {
		if err != http.ErrServerClosed {
			return fmt.Errorf("HTTP/3 server '%s' error: %w", l.Name, err)
		}
	}
	return nil
}

func (s *Server) startHTTPMultiListener(l config.Listener) error {
	handler, err := s.buildListenerHandler(l)
	if err != nil {
		return err
	}

	srv, err := listener.NewHTTPMultiServerWithKeyPassphrase(
		l.Address,
		l.TLS.Insecure,
		l.TLS.CertFile,
		l.TLS.KeyFile,
		l.TLS.KeyPassphrase,
		l.TLS.CAFile,
		l.TLS.CRLFile,
		l.TLS.OCSPURL,
		handler,
	)
	if err != nil {
		return fmt.Errorf("failed to create HTTP multi server '%s': %w", l.Name, err)
	}
	if !s.registerHTTPMultiServer(srv) {
		return nil
	}
	log.Printf("HTTP multi listener '%s' started on %s\n", l.Name, l.Address)
	if err := srv.ListenAndServeMulti(handler); err != nil {
		if err != httpmulti.ErrClosedListener && err != http.ErrServerClosed {
			return fmt.Errorf("HTTP multi server '%s' error: %w", l.Name, err)
		}
	}
	return nil
}

func (s *Server) startTCPListener(l config.Listener) error {
	ln, err := listener.NewTCPListenerWithKeyPassphrase(
		l.Address,
		l.TLS.Insecure,
		l.TLS.CertFile,
		l.TLS.KeyFile,
		l.TLS.KeyPassphrase,
		l.TLS.CAFile,
		l.TLS.CRLFile,
		l.TLS.OCSPURL,
		l.TLS.MinVersion,
	)
	if err != nil {
		return fmt.Errorf("failed to create TCP listener '%s': %w", l.Name, err)
	}
	ln = newLimitedListener(ln, l.MaxConnections)
	if !s.registerTCPListener(ln) {
		return nil
	}
	log.Printf("TCP listener '%s' started on %s\n", l.Name, l.Address)
	if err := listener.HandleTCPListenerWithChecksAndStreamLimit(s.ctx, ln, l.Backends, l.InitialBytes, l.MaxStreamBytes, l.Routes); err != nil && err != context.Canceled {
		return fmt.Errorf("TCP listener '%s' error: %w", l.Name, err)
	}
	return nil
}

func (s *Server) startUnixTCPListener(l config.Listener) error {
	ln, err := listener.NewUnixTCPListenerWithKeyPassphrase(
		l.Address,
		l.TLS.Insecure,
		l.TLS.CertFile,
		l.TLS.KeyFile,
		l.TLS.KeyPassphrase,
		l.TLS.CAFile,
		l.TLS.CRLFile,
		l.TLS.OCSPURL,
		l.TLS.MinVersion,
	)
	if err != nil {
		return fmt.Errorf("failed to create Unix TCP listener '%s': %w", l.Name, err)
	}
	ln = newLimitedListener(ln, l.MaxConnections)
	if !s.registerTCPListener(ln) {
		return nil
	}
	log.Printf("Unix TCP listener '%s' started on %s\n", l.Name, l.Address)
	if err := listener.HandleTCPListenerWithChecksAndStreamLimit(s.ctx, ln, l.Backends, l.InitialBytes, l.MaxStreamBytes, l.Routes); err != nil && err != context.Canceled {
		return fmt.Errorf("Unix TCP listener '%s' error: %w", l.Name, err)
	}
	return nil
}
