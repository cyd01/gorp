package helper

import (
"crypto/ecdsa"
"crypto/elliptic"
"crypto/rand"
"crypto/x509"
"crypto/x509/pkix"
"encoding/pem"
"math/big"
"net"
"os"
"path/filepath"
"time"
)

func GenerateTestCerts(dir string) error {
if err := os.MkdirAll(dir, 0755); err != nil {
return err
}

// 1. Generate CA
caPriv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
if err != nil {
return err
}

caTemplate := &x509.Certificate{
SerialNumber: big.NewInt(1),
Subject: pkix.Name{
Organization: []string{"Test CA"},
CommonName:   "Test CA",
},
NotBefore:             time.Now().Add(-1 * time.Hour),
NotAfter:              time.Now().Add(24 * time.Hour),
IsCA:                  true,
KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
BasicConstraintsValid: true,
}

caBytes, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caPriv.PublicKey, caPriv)
if err != nil {
return err
}

caCertFile := filepath.Join(dir, "ca.crt")
caKeyFile := filepath.Join(dir, "ca.key")

caCertOut, err := os.Create(caCertFile)
if err != nil {
return err
}
if err := pem.Encode(caCertOut, &pem.Block{Type: "CERTIFICATE", Bytes: caBytes}); err != nil {
return err
}
caCertOut.Close()

caKeyOut, err := os.OpenFile(caKeyFile, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
if err != nil {
return err
}
caKeyBytes, err := x509.MarshalECPrivateKey(caPriv)
if err != nil {
return err
}
if err := pem.Encode(caKeyOut, &pem.Block{Type: "EC PRIVATE KEY", Bytes: caKeyBytes}); err != nil {
return err
}
caKeyOut.Close()

// 2. Generate Server Cert
serverPriv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
if err != nil {
return err
}

serverTemplate := &x509.Certificate{
SerialNumber: big.NewInt(2),
Subject: pkix.Name{
Organization: []string{"Test Org"},
CommonName:   "localhost",
},
DNSNames:              []string{"localhost"},
IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
NotBefore:             time.Now().Add(-1 * time.Hour),
NotAfter:              time.Now().Add(24 * time.Hour),
ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
BasicConstraintsValid: true,
}

serverBytes, err := x509.CreateCertificate(rand.Reader, serverTemplate, caTemplate, &serverPriv.PublicKey, caPriv)
if err != nil {
return err
}

serverCertFile := filepath.Join(dir, "server.crt")
serverKeyFile := filepath.Join(dir, "server.key")

serverCertOut, err := os.Create(serverCertFile)
if err != nil {
return err
}
if err := pem.Encode(serverCertOut, &pem.Block{Type: "CERTIFICATE", Bytes: serverBytes}); err != nil {
return err
}
serverCertOut.Close()

serverKeyOut, err := os.OpenFile(serverKeyFile, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
if err != nil {
return err
}
serverKeyBytes, err := x509.MarshalECPrivateKey(serverPriv)
if err != nil {
return err
}
if err := pem.Encode(serverKeyOut, &pem.Block{Type: "EC PRIVATE KEY", Bytes: serverKeyBytes}); err != nil {
return err
}
serverKeyOut.Close()

return nil
}
