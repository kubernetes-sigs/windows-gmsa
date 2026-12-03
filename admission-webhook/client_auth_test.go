package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestClientAuthTLSConfig(t *testing.T) {
	_, _, rootPEM := newClientAuthTestCA(t)
	for _, testCase := range []struct {
		name    string
		bundle  []byte
		wantErr bool
	}{
		{name: "valid CA", bundle: rootPEM},
		{name: "empty file", wantErr: true},
		{name: "invalid PEM", bundle: []byte("not a certificate"), wantErr: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "client-ca.pem")
			if err := os.WriteFile(path, testCase.bundle, 0600); err != nil {
				t.Fatal(err)
			}
			config, err := clientAuthTLSConfig(path)
			if testCase.wantErr {
				if err == nil || config != nil {
					t.Fatal("invalid CA must not produce a usable TLS config")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if config.ClientAuth != tls.RequireAndVerifyClientCert || config.ClientCAs == nil {
				t.Fatal("configured CA must require and verify client certificates")
			}
		})
	}
	if config, err := clientAuthTLSConfig(filepath.Join(t.TempDir(), "missing.pem")); err == nil || config != nil {
		t.Fatal("missing client CA must fail closed")
	}
	config, err := clientAuthTLSConfig("")
	if err != nil || config.ClientAuth != tls.NoClientCert {
		t.Fatal("legacy mode must remain explicit when no client CA is configured")
	}
}

func newClientAuthTestCA(t *testing.T) (*x509.Certificate, *ecdsa.PrivateKey, []byte) {
	t.Helper()
	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test client CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	certDER, err := x509.CreateCertificate(rand.Reader, template, template, &privateKey.PublicKey, privateKey)
	if err != nil {
		t.Fatal(err)
	}
	certificate, err := x509.ParseCertificate(certDER)
	if err != nil {
		t.Fatal(err)
	}
	return certificate, privateKey, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER})
}
