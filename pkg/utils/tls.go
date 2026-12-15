package utils

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"time"
)

var (
	errInvalidPEM  = errors.New("certificate input is not a valid PEM block")
	errCertParse   = errors.New("failed to parse certificate")
	errNoCertInPEM = errors.New("no certificate found in PEM block")
)

// ParsePEMCertChain takes a certification chain in PEM format, parses it, and
// returns it as a slice of x509.Certificate. If the decoding or the parsing
// fails, an error is returned.
func ParsePEMCertChain(pemCert string) ([]*x509.Certificate, error) {
	var certChain []*x509.Certificate

	rest := []byte(pemCert)

	for len(rest) > 0 {
		var block *pem.Block

		block, rest = pem.Decode(rest)
		if block == nil || block.Type != "CERTIFICATE" {
			return nil, errInvalidPEM
		}

		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, errCertParse
		}

		certChain = append(certChain, cert)
	}

	if len(certChain) == 0 {
		return nil, errNoCertInPEM
	}

	return certChain, nil
}

// KeyUsageToStrings returns a slice containing string representations of the
// usages contained in the given x509.KeyUsage.
func KeyUsageToStrings(keyUsage x509.KeyUsage) []string {
	var usages []string

	if keyUsage&x509.KeyUsageDigitalSignature != 0 {
		usages = append(usages, "Digital Signature")
	}

	if keyUsage&x509.KeyUsageContentCommitment != 0 {
		usages = append(usages, "Content Commitment")
	}

	if keyUsage&x509.KeyUsageKeyEncipherment != 0 {
		usages = append(usages, "Key Encipherment")
	}

	if keyUsage&x509.KeyUsageDataEncipherment != 0 {
		usages = append(usages, "Data Encipherment")
	}

	if keyUsage&x509.KeyUsageKeyAgreement != 0 {
		usages = append(usages, "Key Agreement")
	}

	if keyUsage&x509.KeyUsageCertSign != 0 {
		usages = append(usages, "Certificate Sign")
	}

	if keyUsage&x509.KeyUsageCRLSign != 0 {
		usages = append(usages, "CRL Sign")
	}

	if keyUsage&x509.KeyUsageEncipherOnly != 0 {
		usages = append(usages, "Encipher Only")
	}

	if keyUsage&x509.KeyUsageDecipherOnly != 0 {
		usages = append(usages, "Decipher Only")
	}

	return usages
}

// ExtKeyUsageToString returns a slice of string representations of the given
// list of x509.ExtKeyUsage.
func ExtKeyUsageToString(keyUsage x509.ExtKeyUsage) string {
	switch keyUsage {
	case x509.ExtKeyUsageServerAuth:
		return "Server Auth"
	case x509.ExtKeyUsageClientAuth:
		return "Client Auth"
	case x509.ExtKeyUsageCodeSigning:
		return "Code Signing"
	case x509.ExtKeyUsageEmailProtection:
		return "Email Protection"
	case x509.ExtKeyUsageIPSECEndSystem:
		return "IPSEC End System"
	case x509.ExtKeyUsageIPSECTunnel:
		return "IPSEC Tunnel"
	case x509.ExtKeyUsageIPSECUser:
		return "IPSEC User"
	case x509.ExtKeyUsageTimeStamping:
		return "Time Stamping"
	case x509.ExtKeyUsageOCSPSigning:
		return "OCSP Signing"
	case x509.ExtKeyUsageMicrosoftServerGatedCrypto:
		return "Microsoft Server Gated Crypto"
	case x509.ExtKeyUsageNetscapeServerGatedCrypto:
		return "Netscape Server Gated Crypto"
	case x509.ExtKeyUsageMicrosoftCommercialCodeSigning:
		return "Microsoft Commercial Code Signing"
	case x509.ExtKeyUsageMicrosoftKernelCodeSigning:
		return "Microsoft Kernel Code Signing"
	default:
		return "Unknown"
	}
}

func ExtKeyUsagesToStrings(keyUsages []x509.ExtKeyUsage) []string {
	var usages []string

	for _, keyUsage := range keyUsages {
		usages = append(usages, ExtKeyUsageToString(keyUsage))
	}

	return usages
}

func X509KeyPair(certPEM, keyPEM string) (tls.Certificate, error) {
	//nolint:wrapcheck //this is just a helper to avoid casting, no need to wrap
	return tls.X509KeyPair([]byte(certPEM), []byte(keyPEM))
}

// ValidAt tells whether the given time is within the validity period of the
// certificate, its two ends included, as the verification of a chain does.
func ValidAt(cert *x509.Certificate, at time.Time) bool {
	return cert != nil && !at.Before(cert.NotBefore) && !at.After(cert.NotAfter)
}
