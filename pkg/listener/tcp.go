package listener

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"log"
	"math/rand"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/cyd01/gorp/pkg/config"
	"github.com/cyd01/gorp/pkg/helper"
	"github.com/cyd01/gorp/pkg/routing"
)

func StartTCP(address string, insecure bool, cert, key, ca, crl, ocspURL string, backends []config.Backend, minVersion ...string) error {
	if len(backends) == 0 {
		log.Println("Warning: no backends configured for TCP listener")
	}

	listener, err := NewTCPListener(address, insecure, cert, key, ca, crl, ocspURL, minVersion...)
	if err != nil {
		return err
	}
	defer listener.Close()

	log.Printf("TCP listener started on %s\n", address)

	if err := HandleTCPListener(context.Background(), listener, backends, nil); err != nil && err != context.Canceled {
		return err
	}
	return nil
}

func NewTCPListener(address string, insecure bool, cert, key, ca, crl, ocspURL string, minVersion ...string) (net.Listener, error) {
	return NewTCPListenerWithKeyPassphrase(address, insecure, cert, key, "", ca, crl, ocspURL, minVersion...)
}

func NewTCPListenerWithKeyPassphrase(address string, insecure bool, cert, key, keyPassphrase, ca, crl, ocspURL string, minVersion ...string) (net.Listener, error) {
	ln, err := net.Listen("tcp", address)
	if err != nil {
		return nil, err
	}
	return wrapTCPListenerTLS(ln, insecure, cert, key, keyPassphrase, ca, crl, ocspURL, minVersion...)
}

func NewUnixTCPListener(path string, insecure bool, cert, key, ca, crl, ocspURL string, minVersion ...string) (net.Listener, error) {
	return NewUnixTCPListenerWithKeyPassphrase(path, insecure, cert, key, "", ca, crl, ocspURL, minVersion...)
}

func NewUnixTCPListenerWithKeyPassphrase(path string, insecure bool, cert, key, keyPassphrase, ca, crl, ocspURL string, minVersion ...string) (net.Listener, error) {
	ln, err := NewUnixListener(path)
	if err != nil {
		return nil, err
	}
	return wrapTCPListenerTLS(ln, insecure, cert, key, keyPassphrase, ca, crl, ocspURL, minVersion...)
}

func wrapTCPListenerTLS(ln net.Listener, insecure bool, cert, key, keyPassphrase, ca, crl, ocspURL string, minVersion ...string) (net.Listener, error) {
	if cert == "" || key == "" {
		return ln, nil
	}
	configuredMinVersion := ""
	if len(minVersion) > 0 {
		configuredMinVersion = minVersion[0]
	}
	tlsConfig, err := helper.BuildTLSConfigForDownstream(insecure, cert, key, ca, crl, ocspURL, configuredMinVersion, keyPassphrase)
	if err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("failed to build TLS config: %w", err)
	}
	return &tlsListener{Listener: ln, config: tlsConfig}, nil
}

type tlsListener struct {
	net.Listener
	config *tls.Config
}

func (l *tlsListener) TLSConfig() (*tls.Config, bool) {
	return l.config, true
}

func HandleTCPListener(ctx context.Context, listener net.Listener, backends []config.Backend, routeSets ...[]config.TCPRoute) error {
	return handleTCPListener(ctx, listener, backends, nil, routeSets...)
}

func HandleTCPListenerWithChecks(ctx context.Context, listener net.Listener, backends []config.Backend, checks []config.TCPByteCheck, routeSets ...[]config.TCPRoute) error {
	return handleTCPListenerWithLimit(ctx, listener, backends, checks, 0, routeSets...)
}

func HandleTCPListenerWithChecksAndStreamLimit(ctx context.Context, listener net.Listener, backends []config.Backend, checks []config.TCPByteCheck, maxStreamBytes int64, routes []config.TCPRoute) error {
	return handleTCPListenerWithLimit(ctx, listener, backends, checks, maxStreamBytes, routes)
}

func handleTCPListener(ctx context.Context, listener net.Listener, backends []config.Backend, checks []config.TCPByteCheck, routeSets ...[]config.TCPRoute) error {
	return handleTCPListenerWithLimit(ctx, listener, backends, checks, 0, routeSets...)
}

func handleTCPListenerWithLimit(ctx context.Context, listener net.Listener, backends []config.Backend, checks []config.TCPByteCheck, maxStreamBytes int64, routeSets ...[]config.TCPRoute) error {
	var routes []config.TCPRoute
	if len(routeSets) > 0 {
		routes = routeSets[0]
	}
	if len(backends) == 0 {
		if len(routes) == 0 {
			return fmt.Errorf("no backends configured for TCP listener")
		}
	}

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		// Set a read deadline to allow context checking
		if tcpListener, ok := listener.(*net.TCPListener); ok {
			tcpListener.SetDeadline(time.Now().Add(1 * time.Second))
		}

		clientConn, err := listener.Accept()
		if err != nil {
			// Check if it's a timeout or context canceled
			if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
				continue
			}
			// If context is done, exit gracefully
			select {
			case <-ctx.Done():
				return ctx.Err()
			default:
				log.Printf("Error accepting connection: %v\n", err)
				continue
			}
		}

		go handleTCPConnection(clientConn, backends, routes, listener, checks, maxStreamBytes)
	}
}

func handleTCPConnection(clientConn net.Conn, backends []config.Backend, routes []config.TCPRoute, listener net.Listener, checks []config.TCPByteCheck, maxStreamBytes int64) {
	defer func(conn net.Conn) {
		_ = conn.Close()
	}(clientConn)

	tlsProvider, isTLS := listener.(interface{ TLSConfig() (*tls.Config, bool) })
	var tlsConfig *tls.Config
	if isTLS {
		tlsConfig, isTLS = tlsProvider.TLSConfig()
	}
	if isTLS && tlsConfig != nil {
		if err := clientConn.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
			log.Printf("Error setting TLS handshake deadline: %v\n", err)
		}
		hello, reader, err := peekClientHello(clientConn)
		if err != nil {
			log.Printf("Error reading TLS ClientHello: %v\n", err)
			return
		}
		_ = clientConn.SetReadDeadline(time.Time{})
		selectedRoute := selectTCPRoute(hello.ServerName, routes)
		backends = selectTCPBackends(hello.ServerName, backends, routes)
		if len(backends) == 0 {
			log.Printf("No backend configured for SNI %q\n", hello.ServerName)
			return
		}
		serverTLSConfig := tlsConfig
		if selectedRoute != nil && selectedRoute.TLS != nil && selectedRoute.TLS.CertFile != "" && selectedRoute.TLS.KeyFile != "" {
			serverTLSConfig, err = helper.BuildTLSConfigForDownstream(selectedRoute.TLS.Insecure, selectedRoute.TLS.CertFile, selectedRoute.TLS.KeyFile, selectedRoute.TLS.CAFile, selectedRoute.TLS.CRLFile, selectedRoute.TLS.OCSPURL, selectedRoute.TLS.MinVersion, selectedRoute.TLS.KeyPassphrase)
			if err != nil {
				log.Printf("Error building TLS config for route %q: %v\n", selectedRoute.Name, err)
				return
			}
		}
		clientConn = tls.Server(&bufferedConn{Conn: clientConn, reader: reader}, serverTLSConfig)
		if err := clientConn.(*tls.Conn).Handshake(); err != nil {
			log.Printf("Error completing TLS handshake: %v\n", err)
			return
		}
	}
	if len(checks) > 0 {
		var err error
		clientConn, err = validateInitialBytes(clientConn, checks)
		if err != nil {
			log.Printf("Initial TCP byte check failed: %v", err)
			return
		}
	}

	if len(backends) == 0 {
		log.Println("No available backends")
		return
	}

	// Select a random backend
	backend := backends[rand.Intn(len(backends))]

	// Parse backend URL (expected format: tcp://host:port)
	backendAddr, _ := strings.CutPrefix(backend.URL, "tcp://")
	if backendAddr == "" {
		log.Printf("Backend %s has empty URL\n", backend.Name)
		return
	}

	// Connect to backend
	var backendConn net.Conn
	var err error
	if backend.ForceTLS {
		tlsConfig, err := helper.BuildTLSConfigForUpstream(backend.TLS.Insecure, backend.TLS.ServerName, backend.TLS.CAFile, backend.TLS.CertFile, backend.TLS.KeyFile, backend.TLS.KeyPassphrase)
		if err != nil {
			log.Printf("Error building TLS config for backend %s: %v\n", backend.Name, err)
			return
		}
		backendConn, err = tls.Dial("tcp", backendAddr, tlsConfig)
		if err != nil {
			log.Printf("Error connecting to backend %s with TLS: %v\n", backend.Name, err)
			return
		}
	} else {
		timeout := 30 * time.Second
		if len(backend.Timeout) > 0 {
			if d, err := time.ParseDuration(backend.Timeout); err == nil {
				timeout = d
			}
		}
		backendConn, err = net.DialTimeout("tcp", backendAddr, timeout)
		if err != nil {
			log.Printf("Error connecting to backend %s: %v\n", backend.Name, err)
			return
		}
	}
	defer backendConn.Close()

	if maxStreamBytes <= 0 {
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			_, _ = io.Copy(clientConn, backendConn)
			closeWrite(clientConn)
			wg.Done()
		}()
		go func() {
			_, _ = io.Copy(backendConn, clientConn)
			if backend.ForceTLS {
				backendConn.(*tls.Conn).CloseWrite()
			} else {
				backendConn.(*net.TCPConn).CloseWrite()
			}
			wg.Done()
		}()
		wg.Wait()
		return
	}

	copyDuplex(clientConn, backendConn, maxStreamBytes, clientConn)
}

func validateInitialBytes(conn net.Conn, checks []config.TCPByteCheck) (net.Conn, error) {
	initial := make([]byte, len(checks))
	if _, err := io.ReadFull(conn, initial); err != nil {
		return nil, fmt.Errorf("read initial bytes: %w", err)
	}
	for index, check := range checks {
		if check.Any {
			continue
		}
		matched := false
		for _, value := range check.Values {
			if initial[index] == value {
				matched = true
				break
			}
		}
		if !matched {
			return nil, fmt.Errorf("byte %d has value %d", index+1, initial[index])
		}
	}
	return &bufferedConn{Conn: conn, reader: io.MultiReader(bytes.NewReader(initial), conn)}, nil
}

func closeWrite(conn net.Conn) {
	if writer, ok := conn.(interface{ CloseWrite() error }); ok {
		_ = writer.CloseWrite()
	}
}

type bufferedConn struct {
	net.Conn
	reader io.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) {
	return c.reader.Read(p)
}

func selectTCPRoute(serverName string, routes []config.TCPRoute) *config.TCPRoute {
	for _, route := range routes {
		for _, host := range route.Hosts {
			if routing.MatchWildcard(strings.ToLower(host), strings.ToLower(serverName)) {
				return &route
			}
		}
	}
	return nil
}

func selectTCPBackends(serverName string, fallback []config.Backend, routes []config.TCPRoute) []config.Backend {
	for _, route := range routes {
		for _, host := range route.Hosts {
			if routing.MatchWildcard(strings.ToLower(host), strings.ToLower(serverName)) {
				return route.Backends
			}
		}
	}
	return fallback
}
