package helper

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/youmark/pkcs8"
	ocspx "golang.org/x/crypto/ocsp"
)

func TestParseTLSVersion2(t *testing.T) {
	tests := map[string]uint16{
		"TLS1.0": tls.VersionTLS10,
		"TLS1.1": tls.VersionTLS11,
		"TLS1.2": tls.VersionTLS12,
		"TLS1.3": tls.VersionTLS13,
	}
	for value, want := range tests {
		got, err := ParseTLSVersion(value)
		if err != nil {
			t.Fatalf("ParseTLSVersion(%q): %v", value, err)
		}
		if got != want {
			t.Errorf("ParseTLSVersion(%q) = %d, want %d", value, got, want)
		}
	}
	if _, err := ParseTLSVersion("TLS2.0"); err == nil {
		t.Fatal("ParseTLSVersion(TLS2.0) should fail")
	}
}

func TestTLSConfigBuildersLoadPassphraseProtectedKeys(t *testing.T) {
	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(privateKey)
	if err != nil {
		t.Fatal(err)
	}
	encryptedKey, err := x509.EncryptPEMBlock(rand.Reader, "EC PRIVATE KEY", keyDER, []byte("correct horse"), x509.PEMCipherAES256)
	if err != nil {
		t.Fatal(err)
	}
	certTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "server.example"},
		NotBefore:             time.Now().Add(-time.Minute),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	certDER, err := x509.CreateCertificate(rand.Reader, certTemplate, certTemplate, &privateKey.PublicKey, privateKey)
	if err != nil {
		t.Fatal(err)
	}

	directory := t.TempDir()
	certFile := filepath.Join(directory, "server.crt")
	keyFile := filepath.Join(directory, "server.key")
	if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER}), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(encryptedKey), 0600); err != nil {
		t.Fatal(err)
	}

	builders := map[string]func(string) error{
		"downstream": func(passphrase string) error {
			_, err := BuildTLSConfigForDownstream(false, certFile, keyFile, "", "", "", "", passphrase)
			return err
		},
		"upstream": func(passphrase string) error {
			_, err := BuildTLSConfigForUpstream(false, "", "", certFile, keyFile, passphrase)
			return err
		},
	}
	for name, build := range builders {
		t.Run(name, func(t *testing.T) {
			if err := build("correct horse"); err != nil {
				t.Fatalf("build with correct passphrase: %v", err)
			}
			if err := build("wrong passphrase"); err == nil {
				t.Fatal("build with incorrect passphrase succeeded")
			}
		})
	}
}

func TestLoadX509KeyPairPrivateKeyFormats(t *testing.T) {
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	type keyFormat struct {
		name      string
		key       crypto.Signer
		blockType string
		marshal   func() ([]byte, error)
	}
	formats := []keyFormat{
		{name: "RSA_PKCS1", key: rsaKey, blockType: "RSA PRIVATE KEY", marshal: func() ([]byte, error) { return x509.MarshalPKCS1PrivateKey(rsaKey), nil }},
		{name: "ECDSA_SEC1", key: ecKey, blockType: "EC PRIVATE KEY", marshal: func() ([]byte, error) { return x509.MarshalECPrivateKey(ecKey) }},
		{name: "RSA_PKCS8", key: rsaKey, blockType: "PRIVATE KEY", marshal: func() ([]byte, error) { return x509.MarshalPKCS8PrivateKey(rsaKey) }},
		{name: "ECDSA_PKCS8", key: ecKey, blockType: "PRIVATE KEY", marshal: func() ([]byte, error) { return x509.MarshalPKCS8PrivateKey(ecKey) }},
	}
	const passphrase = "correct horse"

	for i, format := range formats {
		keyDER, err := format.marshal()
		if err != nil {
			t.Fatalf("marshal %s key: %v", format.name, err)
		}
		certTemplate := &x509.Certificate{
			SerialNumber:          big.NewInt(int64(i + 1)),
			Subject:               pkix.Name{CommonName: "server.example"},
			NotBefore:             time.Now().Add(-time.Minute),
			NotAfter:              time.Now().Add(time.Hour),
			KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
			ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
			BasicConstraintsValid: true,
		}
		certDER, err := x509.CreateCertificate(rand.Reader, certTemplate, certTemplate, format.key.Public(), format.key)
		if err != nil {
			t.Fatalf("create %s certificate: %v", format.name, err)
		}
		certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER})

		t.Run(format.name, func(t *testing.T) {
			keyPEM := pem.EncodeToMemory(&pem.Block{Type: format.blockType, Bytes: keyDER})
			if _, err := loadX509KeyPair(certPEM, keyPEM, ""); err != nil {
				t.Fatalf("load without passphrase: %v", err)
			}
			if _, err := loadX509KeyPair(certPEM, keyPEM, passphrase); err != nil {
				t.Fatalf("load unencrypted key with passphrase configured: %v", err)
			}

			legacyEncrypted, err := x509.EncryptPEMBlock(rand.Reader, format.blockType, keyDER, []byte(passphrase), x509.PEMCipherAES256)
			if err != nil {
				t.Fatalf("encrypt legacy PEM key: %v", err)
			}
			if _, err := loadX509KeyPair(certPEM, pem.EncodeToMemory(legacyEncrypted), passphrase); err != nil {
				t.Fatalf("load legacy encrypted PEM key: %v", err)
			}
			if _, err := loadX509KeyPair(certPEM, pem.EncodeToMemory(legacyEncrypted), "wrong passphrase"); err == nil {
				t.Fatal("load legacy encrypted PEM key with wrong passphrase succeeded")
			}

			pkcs8Encrypted, err := pkcs8.MarshalPrivateKey(format.key, []byte(passphrase), pkcs8.DefaultOpts)
			if err != nil {
				t.Fatalf("encrypt PKCS#8 key: %v", err)
			}
			encryptedPEM := pem.EncodeToMemory(&pem.Block{Type: "ENCRYPTED PRIVATE KEY", Bytes: pkcs8Encrypted})
			if _, err := loadX509KeyPair(certPEM, encryptedPEM, passphrase); err != nil {
				t.Fatalf("load encrypted PKCS#8 key: %v", err)
			}
			if _, err := loadX509KeyPair(certPEM, encryptedPEM, "wrong passphrase"); err == nil {
				t.Fatal("load encrypted PKCS#8 key with wrong passphrase succeeded")
			}
		})
	}
}

func TestBuildDynamicTLSConfig2(t *testing.T) {
	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test CA"},
		NotBefore:             time.Now().Add(-time.Minute),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &privateKey.PublicKey, privateKey)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(privateKey)
	if err != nil {
		t.Fatal(err)
	}
	encryptedKey, err := x509.EncryptPEMBlock(rand.Reader, "PRIVATE KEY", keyDER, []byte("correct horse"), x509.PEMCipherAES256)
	if err != nil {
		t.Fatal(err)
	}
	directory := t.TempDir()
	certFile := filepath.Join(directory, "ca.crt")
	keyFile := filepath.Join(directory, "ca.key")
	if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(encryptedKey), 0600); err != nil {
		t.Fatal(err)
	}

	config, err := BuildDynamicTLSConfig(false, certFile, keyFile, "correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := BuildDynamicTLSConfig(false, certFile, keyFile, "wrong passphrase"); err == nil {
		t.Fatal("BuildDynamicTLSConfig with an incorrect passphrase succeeded")
	}
	first, err := config.GetCertificate(&tls.ClientHelloInfo{ServerName: "Example.test"})
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Leaf.VerifyHostname("example.test"); err != nil {
		t.Fatalf("generated certificate does not verify its hostname: %v", err)
	}
	second, err := config.GetCertificate(&tls.ClientHelloInfo{ServerName: "example.test"})
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatal("expected certificates to be cached by hostname")
	}
}

func TestBuildTLSConfigForDownstreamCRLPrecedesOCSP(t *testing.T) {
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test CA"},
		NotBefore:             time.Now().Add(-time.Minute),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		SubjectKeyId:          []byte{1, 2, 3, 4, 5, 6, 7, 8},
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	certKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leafTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(42),
		Subject:               pkix.Name{CommonName: "client.example"},
		NotBefore:             time.Now().Add(-time.Minute),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
		AuthorityKeyId:        []byte{1, 2, 3, 4, 5, 6, 7, 8},
	}
	certDER, err := x509.CreateCertificate(rand.Reader, leafTemplate, caTemplate, &certKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(certDER)
	if err != nil {
		t.Fatal(err)
	}
	crlTemplate := &x509.RevocationList{
		Number:     big.NewInt(2),
		ThisUpdate: time.Now(),
		NextUpdate: time.Now().Add(time.Hour),
		RevokedCertificateEntries: []x509.RevocationListEntry{{
			SerialNumber:   cert.SerialNumber,
			RevocationTime: time.Now(),
		}},
	}
	crlDER, err := x509.CreateRevocationList(rand.Reader, crlTemplate, caTemplate, caKey)
	if err != nil {
		t.Fatal(err)
	}

	directory := t.TempDir()
	caFile := filepath.Join(directory, "ca.crt")
	crlFile := filepath.Join(directory, "ca.crl")
	ocspURL := "https://example.invalid/ocsp"
	if err := os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(crlFile, pem.EncodeToMemory(&pem.Block{Type: "X509 CRL", Bytes: crlDER}), 0600); err != nil {
		t.Fatal(err)
	}

	cfg, err := BuildTLSConfigForDownstream(false, "", "", caFile, crlFile, ocspURL, "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.VerifyConnection == nil {
		t.Fatal("expected VerifyConnection to be configured")
	}

	err = cfg.VerifyConnection(tls.ConnectionState{PeerCertificates: []*x509.Certificate{cert}})
	if err == nil || !strings.Contains(err.Error(), "revoked") {
		t.Fatalf("expected CRL revocation to win over OCSP; got %v", err)
	}
}

func TestBuildTLSConfigForDownstreamUsesCertificateOCSPFallback(t *testing.T) {
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test CA"},
		NotBefore:             time.Now().Add(-time.Minute),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		SubjectKeyId:          []byte{1, 2, 3, 4, 5, 6, 7, 8},
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}
	certKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leafTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(42),
		Subject:               pkix.Name{CommonName: "client.example"},
		NotBefore:             time.Now().Add(-time.Minute),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
		AuthorityKeyId:        []byte{1, 2, 3, 4, 5, 6, 7, 8},
	}
	clientDER, err := x509.CreateCertificate(rand.Reader, leafTemplate, caTemplate, &certKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	clientCert, err := x509.ParseCertificate(clientDER)
	if err != nil {
		t.Fatal(err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Fatalf("expected POST request")
		}
		response, err := ocspx.CreateResponse(caCert, caCert, ocspx.Response{
			SerialNumber: clientCert.SerialNumber,
			Status:       ocspx.Good,
			ThisUpdate:   time.Now(),
			NextUpdate:   time.Now().Add(time.Hour),
		}, caKey)
		if err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "application/ocsp-response")
		_, _ = w.Write(response)
	}))
	defer server.Close()
	clientCert.OCSPServer = []string{server.URL}

	responseBytes, err := fetchOCSPResponse(clientCert, caCert, "")
	if err != nil {
		t.Fatal(err)
	}
	response, err := ocspx.ParseResponseForCert(responseBytes, clientCert, caCert)
	if err != nil {
		t.Fatal(err)
	}
	if response.Status != ocspx.Good {
		t.Fatalf("expected OCSP GOOD, got %v", response.Status)
	}
}
