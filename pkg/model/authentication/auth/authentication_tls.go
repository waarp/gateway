package auth

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"slices"
	"time"

	"code.waarp.fr/apps/gateway/gateway/pkg/database"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/authentication"
	"code.waarp.fr/apps/gateway/gateway/pkg/utils"
)

const (
	TLSCertificate        = "tls_certificate"
	TLSTrustedCertificate = "trusted_tls_certificate"
)

//nolint:gochecknoinits //init is used by design
func init() {
	authentication.AddExternalCredentialType(TLSCertificate, TLSCertHandler{})
	authentication.AddInternalCredentialType(TLSTrustedCertificate, TLSTrustedCertHandler{})
}

type TLSCertHandler struct{}

func (TLSCertHandler) CanOnlyHaveOne() bool { return false }

func (TLSCertHandler) ToDB(db database.Access, cert, plainPk string) (certificate, encryptedPk string, err error) {
	encryptedPk, err = db.Encrypt(plainPk)
	if err != nil {
		return "", "", fmt.Errorf("failed to encrypt the private key: %w", err)
	}

	return cert, encryptedPk, nil
}

func (TLSCertHandler) FromDB(db database.ReadAccess, cert, encryptedPk string,
) (certificate, plainPk string, err error) {
	plainPk, err = db.Decrypt(encryptedPk)
	if err != nil {
		return "", "", fmt.Errorf("failed to decrypt the private key: %w", err)
	}

	return cert, plainPk, nil
}

func (TLSCertHandler) Validate(db database.ReadAccess, value, value2, _, host string, isServer bool) error {
	if err := checkCert(db, value, value2, host, isServer, time.Time{}); err != nil {
		return fmt.Errorf("failed to validate certificate: %w", err)
	}

	return nil
}

// ErrCertNotValidYet is returned when a certificate whose validity has not
// started is given to an owner that holds no certificate valid at that time.
var ErrCertNotValidYet = errors.New("the certificate is not valid yet, " +
	"and its owner holds no other certificate that is valid today")

// ValidateFor validates a certificate for its owner.
//
// A certificate whose validity has not started prepares a renewal: it is
// accepted beside another certificate of the owner that is valid today, its
// chain being verified at the date its validity starts. Any other
// certificate is verified today.
//
// A certificate written again as it stands was judged when it was
// registered, and is not judged again: one that has expired, or whose owner
// no longer holds a valid one, does not stand in the way of a new name or of
// a key enciphered anew. Its key still has to be its own.
func (TLSCertHandler) ValidateFor(db database.ReadAccess, owner authentication.Owner, credID int64,
	value, value2 string,
) error {
	held, dbErr := heldCertificates(db, owner)
	if dbErr != nil {
		return dbErr
	}

	if slices.ContainsFunc(held, func(cert *heldCertificate) bool {
		return cert.ID == credID && cert.Value == value
	}) {
		if _, pairErr := keyPair(value, value2); pairErr != nil {
			return fmt.Errorf("failed to validate certificate: %w", pairErr)
		}

		return nil
	}

	at, err := verificationTime(held, credID, value, time.Now())
	if err != nil {
		return fmt.Errorf("failed to validate certificate: %w", err)
	}

	if checkErr := checkCert(db, value, value2, owner.Host(), owner.IsServer(), at); checkErr != nil {
		return fmt.Errorf("failed to validate certificate: %w", checkErr)
	}

	return nil
}

// ErrLastCertInForce is the refusal to remove the last certificate in force
// of an owner while a certificate not valid yet stays.
var ErrLastCertInForce = errors.New("this certificate is the last one of its owner that is valid today")

// LastCertInForceError is ErrLastCertInForce with the time from which the
// owner would present a valid certificate again.
type LastCertInForceError struct {
	NextValidFrom time.Time
}

func (e *LastCertInForceError) Error() string {
	return fmt.Sprintf("%v, and what its owner keeps is valid from %s at the earliest: replace this certificate, "+
		"register one that is valid today, or remove first the certificates that are not valid yet",
		ErrLastCertInForce, e.NextValidFrom.UTC().Format("2006-01-02 15:04 UTC"))
}

func (*LastCertInForceError) Unwrap() error { return ErrLastCertInForce }

// ValidateRemoval refuses to remove the last certificate in force of an
// owner that keeps one whose validity has not started: until then, the owner
// would present a certificate that is not valid. An owner is left without
// any certificate freely.
func (TLSCertHandler) ValidateRemoval(db database.ReadAccess, owner authentication.Owner, credID int64) error {
	held, dbErr := heldCertificates(db, owner)
	if dbErr != nil {
		return dbErr
	}

	now := time.Now()

	var (
		removed *x509.Certificate
		next    *x509.Certificate
	)

	for _, cert := range held {
		switch leaf := CertificateLeaf(cert.Value); {
		case cert.ID == credID:
			removed = leaf
		case utils.ValidAt(leaf, now):
			return nil
		case leaf != nil && now.Before(leaf.NotBefore) && (next == nil || leaf.NotBefore.Before(next.NotBefore)):
			next = leaf
		}
	}

	if next == nil || !utils.ValidAt(removed, now) {
		return nil
	}

	return database.NewValidationErrorf("%w", &LastCertInForceError{NextValidFrom: next.NotBefore})
}

// heldCertificates reads the certificates an owner holds.
func heldCertificates(db database.ReadAccess, owner authentication.Owner) ([]*heldCertificate, error) {
	var held database.Slice[*heldCertificate]

	cond, ownerID := owner.GetCredCond()
	if err := db.Select(&held).Where(cond, ownerID).Where("type=?", TLSCertificate).Run(); err != nil {
		return nil, fmt.Errorf("failed to retrieve the certificates of the owner: %w", err)
	}

	return held, nil
}

// verificationTime is the time at which the chain of a certificate is
// verified when it is registered: the start of its validity when that start
// is to come and the owner holds another certificate valid now; the zero
// time, which stands for now, otherwise. "To come" is read on the
// certificate itself, never on the error of a verification: an intermediate
// that has expired fails with the same one.
func verificationTime(held []*heldCertificate, credID int64, certPEM string, now time.Time) (time.Time, error) {
	leaf := CertificateLeaf(certPEM)
	if leaf == nil || !now.Before(leaf.NotBefore) {
		// Valid, expired or unreadable: verified now, which says why it is refused.
		return time.Time{}, nil
	}

	for _, other := range held {
		if other.ID != credID && utils.ValidAt(CertificateLeaf(other.Value), now) {
			return leaf.NotBefore, nil
		}
	}

	return time.Time{}, ErrCertNotValidYet
}

// heldCertificate is what the registration of a certificate reads of the
// other ones its owner holds: their public value. It is not the model on
// purpose: the model deciphers the private key of each, which nothing here
// needs, and a key that does not decipher would fail the registration.
type heldCertificate struct {
	ID    int64  `gorm:"column:id"`
	Value string `gorm:"column:value"`
}

func (*heldCertificate) TableName() string   { return model.TableCredentials }
func (*heldCertificate) Appellation() string { return model.NameCredentials }

// CertificateHasExpired tells whether a value of the given type is a TLS
// certificate, presented or trusted, whose validity has ended at the given
// time: what the registration refuses, and what an import leaves aside.
func CertificateHasExpired(credType, certPEM string, at time.Time) bool {
	if credType != TLSCertificate && credType != TLSTrustedCertificate {
		return false
	}

	leaf := CertificateLeaf(certPEM)

	return leaf != nil && at.After(leaf.NotAfter)
}

// CertificateLeaf is the certificate a PEM text presents: its first certificate, as
// the TLS layer reads it, whatever follows the last block. It is nil when
// the text holds none that parses.
func CertificateLeaf(certPEM string) *x509.Certificate {
	for rest := []byte(certPEM); ; {
		var block *pem.Block
		if block, rest = pem.Decode(rest); block == nil {
			return nil
		}

		if block.Type != "CERTIFICATE" {
			continue
		}

		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil
		}

		return cert
	}
}

type TLSTrustedCertHandler struct{}

func (TLSTrustedCertHandler) CanOnlyHaveOne() bool { return false }

func (TLSTrustedCertHandler) ToDB(_ database.Access, cert, _ string,
) (certificate, _ string, err error) {
	return cert, "", nil
}

func (TLSTrustedCertHandler) Validate(_ database.ReadAccess, value, _, _, host string, isServer bool) error {
	if err := checkRemoteSelfSignedCert(value, host, isServer); err != nil {
		return fmt.Errorf("failed to validate certificate: %w", err)
	}

	return nil
}

func (TLSTrustedCertHandler) Authenticate(db database.ReadAccess,
	owner authentication.Owner, val any,
) (*authentication.Result, error) {
	doVerify := func(chain []*x509.Certificate) (*authentication.Result, error) {
		return AuthenticateRemoteCert(db, owner, chain)
	}

	switch value := val.(type) {
	case *tls.Certificate:
		chain, err := parseTLSCertChain(value)
		if err != nil {
			return nil, err
		}

		return doVerify(chain)
	case []*x509.Certificate:
		return doVerify(value)
	case nil:
		return authentication.Failure("no certificate chain provided"), nil
	default:
		//nolint:err113 //this is a base error
		return nil, fmt.Errorf(`unknown TLS certificate type "%T"`, value)
	}
}

func AuthenticateRemoteCert(db database.ReadAccess, owner authentication.Owner, chain []*x509.Certificate,
) (*authentication.Result, error) {
	if len(chain) == 0 {
		return authentication.Failure("no certificate chain provided"), nil
	}

	rootCAs, trustedCerts, rootErr := makeRootCAs(db, owner)
	if rootErr != nil {
		return nil, rootErr
	}

	usage := x509.ExtKeyUsageServerAuth
	if !owner.IsServer() {
		usage = x509.ExtKeyUsageClientAuth
	}

	if err := verifyCertChain(chain, rootCAs, owner.Host(), usage); err != nil {
		return authentication.Failure(err.Error()), nil
	}

	if !owner.IsServer() {
		if !matchClientCert(owner, trustedCerts, chain[0]) {
			return authentication.Failure("unknown client certificate"), nil
		}
	}

	return authentication.Success(), nil
}

var errInvalidPEM = errors.New("certificate input is not a valid PEM block")

func ParseCertPEM(pemBlock string) (*x509.Certificate, error) {
	var (
		cert  *x509.Certificate
		block *pem.Block
	)

	block, _ = pem.Decode([]byte(pemBlock))
	if block == nil {
		return nil, errInvalidPEM
	}

	if block.Type == "CERTIFICATE" {
		var err error
		if cert, err = x509.ParseCertificate(block.Bytes); err != nil {
			return nil, fmt.Errorf("failed to parsee x509 certificate: %w", err)
		}
	} else {
		//nolint:err113 //this is a base error
		return nil, fmt.Errorf("invalid PEM block type %q", block.Type)
	}

	return cert, nil
}

func ParseRawCertChain(rawCerts [][]byte) ([]*x509.Certificate, error) {
	certs := make([]*x509.Certificate, len(rawCerts))

	for i, rawCert := range rawCerts {
		cert, err := x509.ParseCertificate(rawCert)
		if err != nil {
			return nil, fmt.Errorf("failed to parse x509 certificate: %w", err)
		}

		certs[i] = cert
	}

	return certs, nil
}

// keyPair reads a certificate with the key that has to be its own.
func keyPair(certPEM, keyPEM string) (tls.Certificate, error) {
	tlsCert, err := tls.X509KeyPair([]byte(certPEM), []byte(keyPEM))
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("failed to parse the key/certificate pair: %w", err)
	}

	return tlsCert, nil
}

// checkCert verifies a certificate and its key at the given time, now when
// that time is zero.
func checkCert(db database.ReadAccess, certPEM, keyPEM, host string, isServer bool, at time.Time) error {
	tlsCert, err := keyPair(certPEM, keyPEM)
	if err != nil {
		return err
	}

	chain, err := ParseRawCertChain(tlsCert.Certificate)
	if err != nil {
		return err
	}

	usage := x509.ExtKeyUsageServerAuth
	if !isServer {
		usage = x509.ExtKeyUsageClientAuth
	}

	roots, err := newTLSRootPool(db, host)
	if err != nil {
		return err
	}

	if len(chain) == 1 && bytes.Equal(chain[0].RawIssuer, chain[0].RawSubject) {
		roots.AddCert(chain[0])
	}

	return verifyCertChainAt(chain, roots, host, at, usage)
}

func checkRemoteSelfSignedCert(certPEM, host string, isServer bool) error {
	cert, err := ParseCertPEM(certPEM)
	if err != nil {
		return err
	}

	usage := x509.ExtKeyUsageServerAuth
	if !isServer {
		usage = x509.ExtKeyUsageClientAuth
	}

	roots := x509.NewCertPool()
	roots.AddCert(cert)

	return verifyCertChain([]*x509.Certificate{cert}, roots, host, usage)
}

func parseTLSCertChain(cert *tls.Certificate) ([]*x509.Certificate, error) {
	chain := make([]*x509.Certificate, 0, len(cert.Certificate))

	for _, raw := range cert.Certificate {
		c, err := x509.ParseCertificate(raw)
		if err != nil {
			return nil, fmt.Errorf("failed to parse TLS certificate: %w", err)
		}

		chain = append(chain, c)
	}

	return chain, nil
}

func makeRootCAs(db database.ReadAccess, owner authentication.Owner,
) (*x509.CertPool, []*x509.Certificate, error,
) {
	rootCAs := systemRoots.Clone()

	var trustedCreds model.Credentials
	if err := db.Select(&trustedCreds).Where("type=?", TLSTrustedCertificate).
		Where(owner.GetCredCond()).Run(); err != nil {
		return nil, nil, fmt.Errorf("failed to retrieve the trusted certificates: %w", err)
	}

	trustedCerts := make([]*x509.Certificate, len(trustedCreds))
	for i, cred := range trustedCreds {
		cert, err := ParseCertPEM(cred.Value)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to parse credential %q: %w", cred.Name, err)
		}

		trustedCerts[i] = cert
		rootCAs.AddCert(cert)
	}

	var trustedAuthorities model.Authorities
	if err := db.Select(&trustedAuthorities).Where("type=?", AuthorityTLS).Run(); err != nil {
		return nil, nil, fmt.Errorf("failed to retrieve the TLS certification authorities: %w", err)
	}

	for _, aut := range trustedAuthorities {
		if len(aut.ValidHosts) == 0 || slices.Contains(aut.ValidHosts, owner.Host()) {
			rootCAs.AppendCertsFromPEM([]byte(aut.PublicIdentity))
		}
	}

	return rootCAs, trustedCerts, nil
}

func verifyCertChain(certChain []*x509.Certificate, rootCAs *x509.CertPool,
	host string, usages ...x509.ExtKeyUsage,
) error {
	return verifyCertChainAt(certChain, rootCAs, host, time.Time{}, usages...)
}

// verifyCertChainAt verifies a chain at the given time, now when that time is
// zero.
func verifyCertChainAt(certChain []*x509.Certificate, rootCAs *x509.CertPool,
	host string, at time.Time, usages ...x509.ExtKeyUsage,
) error {
	options := x509.VerifyOptions{
		DNSName:       host,
		Roots:         rootCAs,
		Intermediates: x509.NewCertPool(),
		KeyUsages:     usages,
		CurrentTime:   at,
	}

	for i := 1; i < len(certChain); i++ {
		options.Intermediates.AddCert(certChain[i])
	}

	if _, err := certChain[0].Verify(options); err != nil {
		//nolint:wrapcheck //wrapping here adds nothing
		return err
	}

	return nil
}

func matchClientCert(owner authentication.Owner, trustedCerts []*x509.Certificate,
	leaf *x509.Certificate,
) bool {
	locAcc, isLocAcc := owner.(*model.LocalAccount)
	if !isLocAcc {
		return false
	}

	if slices.Contains(leaf.DNSNames, locAcc.Login) {
		return true
	}

	if leaf.Subject.CommonName == locAcc.Login {
		return true
	}

	for _, candidate := range trustedCerts {
		if candidate.Equal(leaf) {
			return true
		}
	}

	return false
}
