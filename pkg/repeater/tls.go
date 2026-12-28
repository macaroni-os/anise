/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package repeater

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"strings"
	"time"

	"github.com/macaroni-os/anise/pkg/config"
)

const fingerprintPrefix = "sha256:"

// Fingerprint returns the fingerprint of the public key of the
// certificate. It doesn't change if the certificate is renewed with
// the same key.
func Fingerprint(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return fingerprintPrefix + hex.EncodeToString(sum[:])
}

// FileFingerprint returns the fingerprint of the first certificate
// of the PEM file.
func FileFingerprint(file string) (string, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "CERTIFICATE" {
		return "", fmt.Errorf("no certificate available in %s", file)
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return "", err
	}
	return Fingerprint(cert), nil
}

func parseFingerprint(f string) (string, error) {
	f = strings.ToLower(strings.TrimSpace(f))
	data, err := hex.DecodeString(strings.TrimPrefix(f, fingerprintPrefix))
	if err != nil || len(data) != sha256.Size || !strings.HasPrefix(f, fingerprintPrefix) {
		return "", errors.New("invalid fingerprint, the format is sha256:<hex>")
	}
	return f, nil
}

// LoadCertPool reads the CA certificates of the PEM file.
func LoadCertPool(file string) (*x509.CertPool, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(data) {
		return nil, fmt.Errorf("no certificates available in %s", file)
	}
	return pool, nil
}

// clientTlsConfig creates the TLS config used to identify the repeater.
func clientTlsConfig(o *config.AniseRepeaterTls) (*tls.Config, error) {
	ans := &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: o.InsecureSkipVerify,
	}

	if o.CA != "" {
		pool, err := LoadCertPool(o.CA)
		if err != nil {
			return nil, err
		}
		ans.RootCAs = pool
	}

	if o.Cert != "" {
		cert, err := tls.LoadX509KeyPair(o.Cert, o.Key)
		if err != nil {
			return nil, err
		}
		ans.Certificates = []tls.Certificate{cert}
	}

	if o.Fingerprint != "" {
		expected, err := parseFingerprint(o.Fingerprint)
		if err != nil {
			return nil, err
		}
		// Without a CA the certificate could be self-signed: the
		// identity is checked only with the public key. With a CA
		// both the checks are done.
		ans.InsecureSkipVerify = o.CA == ""
		// NOTE: VerifyConnection is called also on resumed sessions.
		ans.VerifyConnection = func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return errors.New("no certificate received from the repeater")
			}
			current := Fingerprint(cs.PeerCertificates[0])
			if subtle.ConstantTimeCompare([]byte(current), []byte(expected)) != 1 {
				return fmt.Errorf("unexpected fingerprint %s of the repeater", current)
			}
			return nil
		}
	}

	return ans, nil
}

// GenerateCert creates a self-signed certificate for the hosts and
// returns its fingerprint. The existing files are never replaced.
func GenerateCert(certFile, keyFile string, hosts []string, days int) (string, error) {
	if len(hosts) == 0 || days <= 0 {
		return "", errors.New("at least one host and one day are required")
	}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return "", err
	}

	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: hosts[0]},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().AddDate(0, 0, days),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	for _, h := range hosts {
		if ip := net.ParseIP(h); ip != nil {
			tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
		} else {
			tmpl.DNSNames = append(tmpl.DNSNames, h)
		}
	}

	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return "", err
	}
	keyDer, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return "", err
	}

	err = writePem(keyFile, "PRIVATE KEY", keyDer, 0600)
	if err != nil {
		return "", err
	}
	err = writePem(certFile, "CERTIFICATE", der, 0644)
	if err != nil {
		os.Remove(keyFile)
		return "", err
	}

	return FileFingerprint(certFile)
}

func writePem(file, t string, der []byte, perm os.FileMode) error {
	fd, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	err = pem.Encode(fd, &pem.Block{Type: t, Bytes: der})
	if errClose := fd.Close(); err == nil {
		err = errClose
	}
	return err
}
