package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWebhookClientAuthentication(t *testing.T) {
	clientCA, clientCAKey, clientCAPEM := newClientAuthTestCA(t)
	otherCA, otherCAKey, _ := newClientAuthTestCA(t)
	serverCA, serverCAKey, serverCAPEM := newClientAuthTestCA(t)
	serverCert, serverKey := newClientAuthTestCertificate(t, serverCA, serverCAKey, x509.ExtKeyUsageServerAuth, time.Now().Add(time.Hour))
	validCert, validKey := newClientAuthTestCertificate(t, clientCA, clientCAKey, x509.ExtKeyUsageClientAuth, time.Now().Add(time.Hour))
	untrustedCert, untrustedKey := newClientAuthTestCertificate(t, otherCA, otherCAKey, x509.ExtKeyUsageClientAuth, time.Now().Add(time.Hour))
	expiredCert, expiredKey := newClientAuthTestCertificate(t, clientCA, clientCAKey, x509.ExtKeyUsageClientAuth, time.Now().Add(-time.Minute))
	wrongUsageCert, wrongUsageKey := newClientAuthTestCertificate(t, clientCA, clientCAKey, x509.ExtKeyUsageServerAuth, time.Now().Add(time.Hour))
	serverRoots := x509.NewCertPool()
	if !serverRoots.AppendCertsFromPEM(serverCAPEM) {
		t.Fatal("unable to load test server CA")
	}
	testDirectory := t.TempDir()
	clientCAPath := writeClientAuthTestFile(t, testDirectory, "client-ca.pem", clientCAPEM)
	serverCertPath := writeClientAuthTestFile(t, testDirectory, "server.pem", serverCert)
	serverKeyPath := writeClientAuthTestFile(t, testDirectory, "server-key.pem", serverKey)

	for _, certReload := range []bool{false, true} {
		t.Run(fmt.Sprintf("reload=%t", certReload), func(t *testing.T) {
			server := newWebhookWithOptions(&dummyKubeClient{}, WithClientCACertPath(clientCAPath), WithCertReload(certReload))
			port := getAvailablePort(t)
			listening := make(chan interface{})
			finished := make(chan error, 1)
			go func() {
				finished <- server.start(port, &tlsConfig{crtPath: serverCertPath, keyPath: serverKeyPath}, listening)
			}()
			select {
			case <-listening:
			case err := <-finished:
				t.Fatalf("server startup failed: %v", err)
			case <-time.After(5 * time.Second):
				t.Fatal("server did not start")
			}
			t.Cleanup(func() {
				if err := server.stop(); err != nil {
					t.Error(err)
				}
				select {
				case err := <-finished:
					if err != nil {
						t.Error(err)
					}
				case <-time.After(5 * time.Second):
					t.Error("server did not stop")
				}
			})
			if server.server.TLSConfig.ClientAuth != tls.RequireAndVerifyClientCert {
				t.Fatal("certificate reload must preserve client authentication")
			}
			for _, testCase := range []struct {
				name    string
				certPEM []byte
				keyPEM  []byte
				allowed bool
			}{
				{name: "no certificate"},
				{name: "trusted client", certPEM: validCert, keyPEM: validKey, allowed: true},
				{name: "untrusted CA", certPEM: untrustedCert, keyPEM: untrustedKey},
				{name: "expired certificate", certPEM: expiredCert, keyPEM: expiredKey},
				{name: "server-only certificate", certPEM: wrongUsageCert, keyPEM: wrongUsageKey},
			} {
				t.Run(testCase.name, func(t *testing.T) {
					clientConfig := &tls.Config{RootCAs: serverRoots, MinVersion: tls.VersionTLS12}
					if testCase.certPEM != nil {
						certificate, err := tls.X509KeyPair(testCase.certPEM, testCase.keyPEM)
						if err != nil {
							t.Fatal(err)
						}
						clientConfig.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
							return &certificate, nil
						}
					}
					transport := &http.Transport{TLSClientConfig: clientConfig}
					defer transport.CloseIdleConnections()
					client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
					for _, route := range []string{"health", "mutate", "validate"} {
						response, err := client.Get(fmt.Sprintf("https://127.0.0.1:%d/%s", port, route))
						if !testCase.allowed {
							if err == nil {
								response.Body.Close()
								t.Fatalf("unauthorized client reached /%s", route)
							}
							continue
						}
						if err != nil {
							t.Fatal(err)
						}
						io.Copy(io.Discard, response.Body)
						response.Body.Close()
						wantStatus := http.StatusMethodNotAllowed
						if route == "health" {
							wantStatus = http.StatusNoContent
						}
						if response.StatusCode != wantStatus {
							t.Fatalf("/%s status = %d, want %d", route, response.StatusCode, wantStatus)
						}
					}
				})
			}
		})
	}
}

func TestWebhookClientAuthenticationRejectsHTTP(t *testing.T) {
	server := newWebhookWithOptions(&dummyKubeClient{}, WithClientCACertPath("client-ca.pem"))
	if err := server.start(0, nil, nil); err == nil || server.server != nil {
		t.Fatal("client authentication must not silently fall back to HTTP")
	}
}

func TestWebhookClientAuthenticationRejectsInvalidCA(t *testing.T) {
	for _, certReload := range []bool{false, true} {
		server := newWebhookWithOptions(&dummyKubeClient{}, WithClientCACertPath(filepath.Join(t.TempDir(), "missing.pem")), WithCertReload(certReload))
		if err := server.start(0, &tlsConfig{}, nil); err == nil || server.server != nil {
			t.Fatal("invalid client CA must fail before creating the server")
		}
	}
}

func newClientAuthTestCertificate(t *testing.T, issuer *x509.Certificate, issuerKey *ecdsa.PrivateKey, usage x509.ExtKeyUsage, expires time.Time) ([]byte, []byte) {
	t.Helper()
	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "test webhook peer"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     expires,
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{usage},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	certDER, err := x509.CreateCertificate(rand.Reader, template, issuer, &privateKey.PublicKey, issuerKey)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(privateKey)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER}), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
}

func writeClientAuthTestFile(t *testing.T, directory, name string, contents []byte) string {
	t.Helper()
	path := filepath.Join(directory, name)
	if err := os.WriteFile(path, contents, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}
