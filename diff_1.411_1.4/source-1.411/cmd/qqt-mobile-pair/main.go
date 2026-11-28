// qqt-mobile-pair creates a private server TLS key and the public certificate
// embedded into its paired APK. Never include the private key in source/APKs.
package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"flag"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func main() {
	output := flag.String("out", "mobile-pair", "output directory")
	hosts := flag.String("hosts", "127.0.0.1,localhost,180.188.24.87,152.136.174.65", "allowed IPs/DNS names")
	flag.Parse()
	if err := run(*output, *hosts); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run(output, hosts string) error {
	certPath, keyPath := filepath.Join(output, "mobile-cert.pem"), filepath.Join(output, "mobile-key.pem")
	if _, err := os.Stat(certPath); !os.IsNotExist(err) {
		return fmt.Errorf("certificate already exists; preserve the APK/server pairing")
	}
	if _, err := os.Stat(keyPath); !os.IsNotExist(err) {
		return fmt.Errorf("private key already exists")
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return err
	}
	template := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "QQTang mobile spectator"}, NotBefore: time.Now().Add(-24 * time.Hour), NotAfter: time.Now().AddDate(2, 0, 0), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true}
	for _, host := range strings.Split(hosts, ",") {
		host = strings.TrimSpace(host)
		if ip := net.ParseIP(host); ip != nil {
			template.IPAddresses = append(template.IPAddresses, ip)
		} else if host != "" {
			template.DNSNames = append(template.DNSNames, host)
		}
	}
	if len(template.IPAddresses)+len(template.DNSNames) == 0 {
		return fmt.Errorf("at least one host is required")
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return err
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(output, 0700); err != nil {
		return err
	}
	if err = os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private}), 0600); err != nil {
		return err
	}
	if err = os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0644); err != nil {
		return err
	}
	digest := sha256.Sum256(der)
	fmt.Println("Public certificate SHA256:", hex.EncodeToString(digest[:]))
	return nil
}
