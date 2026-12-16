// Package certinfo sums up what a certificate or a public key says, for the
// pages that show one without any secret part: the authentication means of
// the servers, partners and accounts, and the authentication authorities.
package certinfo

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"strconv"
	"strings"
	"time"

	"code.waarp.fr/lib/gui"
	"golang.org/x/crypto/ssh"

	"code.waarp.fr/apps/gateway/gateway/pkg/model/authentication/auth"
)

// The validity state of a certificate, as the statuses of the kit show it: a
// round for a valid one, the triangle for one that expires within
// ExpiryWarning, the diamond for an expired one.
const (
	StateOK       = "ok"
	StateWarn     = "warn"
	StateKO       = "ko"
	ExpiryWarning = 30 * 24 * time.Hour
)

// Info is what a certificate or a public key says: the subject, the issuer,
// the validity and the SHA-256 fingerprint of a certificate; the type and the
// fingerprint of a key; the public part in full, shareable.
type Info struct {
	Subject     string
	FullSubject string // the whole distinguished name of a certificate
	Issuer      string
	SelfSigned  bool
	Fingerprint string
	KeyType     string   // of a key; the algorithm and the size of the key of a certificate
	Names       []string // what a certificate covers: its DNS names, then its addresses
	Serial      string   // of a certificate, in hex pairs
	NotBefore   time.Time
	NotAfter    time.Time
	Public      string // a certificate PEM, a public key line
}

// Certificate reads the first certificate of a PEM text; false when it cannot
// be read.
func Certificate(pemText string) (Info, bool) {
	cert, err := auth.ParseCertPEM(pemText)
	if err != nil {
		return Info{}, false
	}

	return Of(cert), true
}

// Chain reads every certificate of a PEM text, in the order written (the
// certificate first, then its intermediates, as the product stores a chain);
// nil when the first one cannot be read. Blocks that are not certificates
// are skipped.
func Chain(pemText string) []Info {
	var infos []Info

	rest := []byte(pemText)

	for {
		var block *pem.Block

		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}

		if block.Type != "CERTIFICATE" {
			continue
		}

		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			break
		}

		infos = append(infos, Of(cert))
	}

	return infos
}

// Of sums up a parsed certificate.
func Of(cert *x509.Certificate) Info {
	sum := sha256.Sum256(cert.Raw)

	return Info{
		Subject:     SubjectOf(cert),
		FullSubject: cert.Subject.String(),
		Issuer:      cert.Issuer.CommonName,
		SelfSigned:  bytes.Equal(cert.RawIssuer, cert.RawSubject),
		Fingerprint: colons(sum[:]),
		KeyType:     keyOf(cert.PublicKey),
		Names:       namesOf(cert),
		Serial:      colons(cert.SerialNumber.Bytes()),
		NotBefore:   cert.NotBefore,
		NotAfter:    cert.NotAfter,
		Public:      string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})),
	}
}

// namesOf lists what a certificate covers.
func namesOf(cert *x509.Certificate) []string {
	names := append([]string(nil), cert.DNSNames...)
	for _, ip := range cert.IPAddresses {
		names = append(names, ip.String())
	}

	return names
}

// keyOf names the algorithm and the size of a public key; empty for a kind
// the pages do not name.
func keyOf(key any) string {
	switch k := key.(type) {
	case *rsa.PublicKey:
		return "RSA " + strconv.Itoa(k.N.BitLen())
	case *ecdsa.PublicKey:
		return "ECDSA " + k.Curve.Params().Name
	case ed25519.PublicKey:
		return "Ed25519"
	default:
		return ""
	}
}

// Nearest is the certificate of a chain that expires first: the validity of
// the chain is the one of that certificate.
func Nearest(chain []Info) Info {
	if len(chain) == 0 {
		return Info{}
	}

	nearest := 0
	for i := range chain {
		if chain[i].NotAfter.Before(chain[nearest].NotAfter) {
			nearest = i
		}
	}

	return chain[nearest]
}

// Key reads the type and the fingerprint of a public key.
func Key(key ssh.PublicKey) Info {
	return Info{KeyType: key.Type(), Fingerprint: ssh.FingerprintSHA256(key)}
}

// SubjectOf names a certificate: its common name, or the first name it is
// issued for, or its whole subject.
func SubjectOf(cert *x509.Certificate) string {
	switch {
	case cert.Subject.CommonName != "":
		return cert.Subject.CommonName
	case len(cert.DNSNames) > 0:
		return cert.DNSNames[0]
	case len(cert.IPAddresses) > 0:
		return cert.IPAddresses[0].String()
	default:
		return cert.Subject.String()
	}
}

// Expiry is the validity state of a certificate: expired, expiring within
// ExpiryWarning, or valid, with its date; nothing when it has no validity (a
// key, an unreadable certificate).
func (i *Info) Expiry(translate gui.Translator, now time.Time) gui.Status {
	if i.NotAfter.IsZero() {
		return gui.Status{}
	}

	date := i.NotAfter.Format(translate("auth.date"))

	switch {
	case i.NotAfter.Before(now):
		return gui.Status{State: StateKO, Label: translate("auth.content.expired", "date", date)}
	case i.NotAfter.Before(now.Add(ExpiryWarning)):
		return gui.Status{State: StateWarn, Label: translate("auth.content.expires", "date", date)}
	default:
		return gui.Status{State: StateOK, Label: translate("auth.content.valid", "date", date)}
	}
}

// colons writes a fingerprint as the certificate tools do: upper-case hex
// pairs separated by colons.
func colons(sum []byte) string {
	const pair = 2 // hex digits per byte

	h := strings.ToUpper(hex.EncodeToString(sum))
	pairs := make([]string, 0, len(h)/pair)

	for i := 0; i+1 < len(h); i += pair {
		pairs = append(pairs, h[i:i+pair])
	}

	return strings.Join(pairs, ":")
}
