package helper

import (
	"crypto/tls"
	"os"
	"path/filepath"
	"testing"
)

func TestParseTLSVersion(t *testing.T) {
	tests := []struct {
		input    string
		expected uint16
		wantErr  bool
	}{
		{"TLS1.0", tls.VersionTLS10, false},
		{"tlsv1.1", tls.VersionTLS11, false},
		{"1.2", tls.VersionTLS12, false},
		{"TLS1.3", tls.VersionTLS13, false},
		{"invalid", 0, true},
		{"", 0, true},
	}

	for _, tt := range tests {
		got, err := ParseTLSVersion(tt.input)
		if (err != nil) != tt.wantErr {
			t.Errorf("ParseTLSVersion(%q) error = %v, wantErr %v", tt.input, err, tt.wantErr)
			continue
		}
		if got != tt.expected {
			t.Errorf("ParseTLSVersion(%q) = %v, want %v", tt.input, got, tt.expected)
		}
	}
}

func TestBuildTLSConfigForUpstream(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "tls_test")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	err = GenerateTestCerts(tmpDir)
	if err != nil {
		t.Fatal(err)
	}

	caFile := filepath.Join(tmpDir, "ca.crt")
	certFile := filepath.Join(tmpDir, "server.crt")
	keyFile := filepath.Join(tmpDir, "server.key")

	t.Run("Insecure", func(t *testing.T) {
		cfg, err := BuildTLSConfigForUpstream(true, "localhost", "", "", "")
		if err != nil {
			t.Fatalf("failed to build config: %v", err)
		}
		if !cfg.InsecureSkipVerify {
			t.Error("expected InsecureSkipVerify to be true")
		}
	})

	t.Run("WithCAAndCert", func(t *testing.T) {
		cfg, err := BuildTLSConfigForUpstream(false, "localhost", caFile, certFile, keyFile)
		if err != nil {
			t.Fatalf("failed to build config: %v", err)
		}
		if cfg.RootCAs == nil {
			t.Error("expected RootCAs to be set")
		}
		if len(cfg.Certificates) == 0 {
			t.Error("expected Certificates to be set")
		}
	})

	t.Run("EmptyFiles", func(t *testing.T) {
		_, err := BuildTLSConfigForUpstream(false, "localhost", "nonexistent", "nonexistent", "nonexistent")
		if err == nil {
			t.Error("expected error for nonexistent files")
		}
	})
}

func TestBuildTLSConfigForDownstream(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "tls_test_downstream")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	err = GenerateTestCerts(tmpDir)
	if err != nil {
		t.Fatal(err)
	}

	caFile := filepath.Join(tmpDir, "ca.crt")
	certFile := filepath.Join(tmpDir, "server.crt")
	keyFile := filepath.Join(tmpDir, "server.key")

	t.Run("BasicConfig", func(t *testing.T) {
		cfg, err := BuildTLSConfigForDownstream(false, certFile, keyFile, caFile, "", "", "")
		if err != nil {
			t.Fatalf("failed to build config: %v", err)
		}
		if cfg.ClientAuth != tls.RequireAndVerifyClientCert {
			t.Error("expected ClientAuth to be RequireAndVerifyClientCert")
		}
		if cfg.ClientCAs == nil {
			t.Error("expected ClientCAs to be set")
		}
	})

	t.Run("WithMinVersion", func(t *testing.T) {
		cfg, err := BuildTLSConfigForDownstream(false, certFile, keyFile, caFile, "", "", "TLS1.3")
		if err != nil {
			t.Fatalf("failed to build config: %v", err)
		}
		if cfg.MinVersion != tls.VersionTLS13 {
			t.Errorf("expected MinVersion TLS1.3, got %v", cfg.MinVersion)
		}
	})
}

func TestBuildDynamicTLSConfig(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "tls_test_dynamic")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	err = GenerateTestCerts(tmpDir)
	if err != nil {
		t.Fatal(err)
	}

	caCertFile := filepath.Join(tmpDir, "ca.crt")
	caKeyFile := filepath.Join(tmpDir, "ca.key")

	t.Run("DynamicCertGeneration", func(t *testing.T) {
		cfg, err := BuildDynamicTLSConfig(false, caCertFile, caKeyFile, "")
		if err != nil {
			t.Fatalf("failed to build dynamic config: %v", err)
		}
		if cfg.GetCertificate == nil {
			t.Fatal("expected GetCertificate to be set")
		}

		// Test SNI for localhost
		cert, err := cfg.GetCertificate(&tls.ClientHelloInfo{ServerName: "localhost"})
		if err != nil {
			t.Fatalf("GetCertificate failed for localhost: %v", err)
		}
		if cert == nil {
			t.Fatal("expected certificate, got nil")
		}

		// Test SNI for another host
		cert, err = cfg.GetCertificate(&tls.ClientHelloInfo{ServerName: "example.com"})
		if err != nil {
			t.Fatalf("GetCertificate failed for example.com: %v", err)
		}
		if cert == nil {
			t.Fatal("expected certificate, got nil")
		}
	})

	t.Run("DynamicTLSWithClientCA", func(t *testing.T) {
		clientCAFile := filepath.Join(tmpDir, "client_ca.crt")
		// Create a client CA (same as our CA for simplicity in testing)
		data, _ := os.ReadFile(caCertFile)
		os.WriteFile(clientCAFile, data, 0644)

		cfg, err := BuildDynamicTLSConfigWithClientCA(false, caCertFile, caKeyFile, "", clientCAFile)
		if err != nil {
			t.Fatalf("failed to build dynamic config with client CA: %v", err)
		}
		if cfg.ClientAuth != tls.RequireAndVerifyClientCert {
			t.Error("expected ClientAuth to be RequireAndVerifyClientCert")
		}
		if cfg.ClientCAs == nil {
			t.Error("expected ClientCAs to be set")
		}
	})
}
