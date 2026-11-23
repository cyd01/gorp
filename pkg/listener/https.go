package listener

import (
	"fmt"
	"log"
	"net/http"

	"github.com/cyd01/gorp/pkg/helper"
)

func StartHTTPS(address string, insecure bool, cert, key, ca, crl, ocspURL string, handler http.Handler, minVersion ...string) error {
	srv, err := NewHTTPSServer(address, insecure, cert, key, ca, crl, ocspURL, handler, minVersion...)
	if err != nil {
		return err
	}
	log.Printf("HTTPS listener started on %s\n", address)
	return srv.ListenAndServeTLS(cert, key)
}

func NewHTTPSServer(address string, insecure bool, cert, key, ca, crl, ocspURL string, handler http.Handler, minVersion ...string) (*http.Server, error) {
	return NewHTTPSServerWithKeyPassphrase(address, insecure, cert, key, "", ca, crl, ocspURL, handler, minVersion...)
}

func NewHTTPSServerWithKeyPassphrase(address string, insecure bool, cert, key, keyPassphrase, ca, crl, ocspURL string, handler http.Handler, minVersion ...string) (*http.Server, error) {
	mux := http.NewServeMux()
	mux.Handle("/", withForwardedClientCertificate(handler))

	configuredMinVersion := ""
	if len(minVersion) > 0 {
		configuredMinVersion = minVersion[0]
	}
	tlsConfig, err := helper.BuildTLSConfigForDownstream(insecure, cert, key, ca, crl, ocspURL, configuredMinVersion, keyPassphrase)
	if err != nil {
		return nil, fmt.Errorf("failed to build TLS config: %w", err)
	}

	srv := &http.Server{
		Addr:      address,
		Handler:   mux,
		TLSConfig: tlsConfig,
	}

	return srv, nil
}

func NewDynamicHTTPSServer(address string, insecure bool, caCert, caKey, caKeyPassphrase string, handler http.Handler, minVersion ...string) (*http.Server, error) {
	return NewDynamicHTTPSServerWithClientCA(address, insecure, caCert, caKey, caKeyPassphrase, "", handler, minVersion...)
}

func NewDynamicHTTPSServerWithClientCA(address string, insecure bool, caCert, caKey, caKeyPassphrase, clientCA string, handler http.Handler, minVersion ...string) (*http.Server, error) {
	mux := http.NewServeMux()
	mux.Handle("/", withForwardedClientCertificate(handler))

	tlsConfig, err := helper.BuildDynamicTLSConfigWithClientCA(insecure, caCert, caKey, caKeyPassphrase, clientCA, minVersion...)
	if err != nil {
		return nil, fmt.Errorf("failed to build dynamic TLS config: %w", err)
	}

	return &http.Server{Addr: address, Handler: mux, TLSConfig: tlsConfig}, nil
}
