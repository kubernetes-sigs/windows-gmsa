package main

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"os"
)

// Fail startup rather than accept unauthenticated clients when a CA bundle is configured incorrectly.
func clientAuthTLSConfig(clientCACertPath string) (*tls.Config, error) {
	serverTLSConfig := &tls.Config{}
	if clientCACertPath == "" {
		return serverTLSConfig, nil
	}
	caPEM, err := os.ReadFile(clientCACertPath)
	if err != nil {
		return nil, fmt.Errorf("read client CA bundle: %w", err)
	}
	clientCAs := x509.NewCertPool()
	if !clientCAs.AppendCertsFromPEM(caPEM) {
		return nil, fmt.Errorf("client CA bundle contains no usable certificates")
	}
	serverTLSConfig.ClientCAs = clientCAs
	serverTLSConfig.ClientAuth = tls.RequireAndVerifyClientCert
	serverTLSConfig.MinVersion = tls.VersionTLS12
	return serverTLSConfig, nil
}
