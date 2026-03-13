package smanager

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"os"
	"time"
)

// generateServiceCert creates a TLS certificate for serviceName signed by the
// CA loaded from caCertPath / caKeyPath.  The resulting PEM-encoded certificate
// and private key are written to certOut and keyOut respectively.
func generateServiceCert(
	serviceName string,
	caCertPath, caKeyPath string,
	certOut, keyOut string,
) error {
	// Load CA certificate.
	caCertPEM, err := os.ReadFile(caCertPath)
	if err != nil {
		return fmt.Errorf("read CA cert %q: %w", caCertPath, err)
	}
	caKeyPEM, err := os.ReadFile(caKeyPath)
	if err != nil {
		return fmt.Errorf("read CA key %q: %w", caKeyPath, err)
	}

	caBlock, _ := pem.Decode(caCertPEM)
	if caBlock == nil {
		return fmt.Errorf("failed to decode CA certificate PEM")
	}
	caCert, err := x509.ParseCertificate(caBlock.Bytes)
	if err != nil {
		return fmt.Errorf("parse CA certificate: %w", err)
	}

	caKeyBlock, _ := pem.Decode(caKeyPEM)
	if caKeyBlock == nil {
		return fmt.Errorf("failed to decode CA key PEM")
	}

	var caPrivKey interface{}
	caPrivKey, err = x509.ParsePKCS8PrivateKey(caKeyBlock.Bytes)
	if err != nil {
		// Fall back to PKCS1 RSA or EC keys embedded by older openssl versions.
		if rsaKey, rsaErr := x509.ParsePKCS1PrivateKey(caKeyBlock.Bytes); rsaErr == nil {
			caPrivKey = rsaKey
		} else if ecKey, ecErr := x509.ParseECPrivateKey(caKeyBlock.Bytes); ecErr == nil {
			caPrivKey = ecKey
		} else {
			return fmt.Errorf("parse CA private key: %w", err)
		}
	}

	// Generate a new ECDSA P-256 key for this service.
	serviceKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return fmt.Errorf("generate service key: %w", err)
	}

	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return fmt.Errorf("generate serial number: %w", err)
	}

	template := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   serviceName,
			Organization: []string{"Keeper"},
		},
		DNSNames:  []string{serviceName},
		NotBefore: time.Now().Add(-time.Minute),
		NotAfter:  time.Now().Add(3650 * 24 * time.Hour),
		KeyUsage:  x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{
			x509.ExtKeyUsageServerAuth,
		},
	}

	certDER, err := x509.CreateCertificate(rand.Reader, template, caCert, &serviceKey.PublicKey, caPrivKey)
	if err != nil {
		return fmt.Errorf("create service certificate: %w", err)
	}

	// Write certificate PEM.
	certFile, err := os.Create(certOut)
	if err != nil {
		return fmt.Errorf("create cert file %q: %w", certOut, err)
	}
	if err := pem.Encode(certFile, &pem.Block{Type: "CERTIFICATE", Bytes: certDER}); err != nil {
		_ = certFile.Close()
		return fmt.Errorf("write cert PEM: %w", err)
	}
	if err := certFile.Close(); err != nil {
		return fmt.Errorf("close cert file: %w", err)
	}

	// Write key PEM.
	keyDER, err := x509.MarshalECPrivateKey(serviceKey)
	if err != nil {
		return fmt.Errorf("marshal service private key: %w", err)
	}
	keyFile, err := os.OpenFile(keyOut, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("create key file %q: %w", keyOut, err)
	}
	if err := pem.Encode(keyFile, &pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}); err != nil {
		_ = keyFile.Close()
		return fmt.Errorf("write key PEM: %w", err)
	}
	if err := keyFile.Close(); err != nil {
		return fmt.Errorf("close key file: %w", err)
	}

	return nil
}
