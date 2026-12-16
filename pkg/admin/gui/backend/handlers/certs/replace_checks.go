package certs

import (
	"bytes"
	"crypto/x509"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/handlers/certchain"
)

// ErrHoldsPrivateKey refuses a private key given where the certificate is
// expected: the operator is told the key went to the wrong field.
var ErrHoldsPrivateKey = errors.New("the text holds a private key")

// The mark that ends the first line of a private key block in a standard PEM
// text (PKCS#8, RSA, EC, encrypted, OpenSSH). Other writings of a key are not
// recognized: they are dropped with the rest of the text.
const privateKeyMark = "PRIVATE KEY-----"

// readDeposit reads the certificate given to replace another one, with its
// intermediates, in any order.
//
// What it returns is the only thing to show again, to carry and to save: the
// certificates encoded again, nothing else of the text given. The text
// itself is never safe to show, even accepted. A text in which a private key
// is recognized is refused before anything is read of it.
func readDeposit(pemText string) (*certchain.Chain, error) {
	if strings.Contains(pemText, privateKeyMark) {
		return nil, ErrHoldsPrivateKey
	}

	certs, err := certchain.Parse(pemText)
	if err != nil {
		return nil, fmt.Errorf("failed to read the certificate given: %w", err)
	}

	chain, err := certchain.Assemble(certs)
	if err != nil {
		return nil, fmt.Errorf("failed to order the certificates given: %w", err)
	}

	return chain, nil
}

// The verdict of a check, from the one that passes to the one that refuses
// the saving.
const (
	levelOK    = "ok"
	levelInfo  = "info"
	levelWarn  = "warn"
	levelBlock = "block"
)

// The checks of a new certificate against the one it replaces.
const (
	checkSame    = "same"     // the certificate given is the current one
	checkExpired = "expired"  // its validity has not ended
	checkStarted = "started"  // its validity has started
	checkNames   = "names"    // it covers the names of the current one
	checkExpiry  = "expiry"   // it ends later
	checkKeyType = "key_type" // its key is of the same type
)

// check is a check of the new certificate and its verdict.
type check struct {
	Name  string
	Level string
}

// verdict is what the page knows of a new certificate before anything is
// saved, from the certificates alone.
type verdict struct {
	Checks []check
	// SameKey: the new certificate was issued for the key of the current
	// one, so that the private key recorded with it still stands.
	SameKey bool
	// LostNames are the names of the current certificate the new one does
	// not cover.
	LostNames []string
	// Gain is how much later the new certificate ends, its intermediates
	// counted; negative when it ends earlier.
	Gain time.Duration
	// ChainOnly: the certificate is the current one, given with other
	// intermediates.
	ChainOnly bool
}

// Blocked tells whether a check refuses the saving.
func (v *verdict) Blocked() bool {
	return slices.ContainsFunc(v.Checks, func(c check) bool { return c.Level == levelBlock })
}

func (v *verdict) add(name, level string) {
	v.Checks = append(v.Checks, check{Name: name, Level: level})
}

// pick is the first level when the condition holds, the second otherwise.
func pick(condition bool, level, otherwise string) string {
	if condition {
		return level
	}

	return otherwise
}

// judge checks a new certificate, given with its intermediates, against
// the one it replaces, at now. Both come as the product stores them: the
// certificate first, then its intermediates.
//
// The product refuses a chain one certificate of which has expired, and a
// trusted certificate whose validity has not started. A presented
// certificate may be registered ahead when its owner holds another one that
// is valid today. The other differences are for the operator to weigh.
//
// The same certificate given with other intermediates is an update of its
// chain; given with the same ones, there is nothing to save.
//
// Neither chain may be empty.
func judge(current, next []*x509.Certificate, role string, now time.Time) *verdict {
	leaf, newLeaf := current[0], next[0]
	sameLeaf := leaf.Equal(newLeaf)
	sameChain := sameLeaf && slices.EqualFunc(current, next, (*x509.Certificate).Equal)

	result := &verdict{
		SameKey:   bytes.Equal(leaf.RawSubjectPublicKeyInfo, newLeaf.RawSubjectPublicKeyInfo),
		Gain:      endOf(next).Sub(endOf(current)),
		ChainOnly: sameLeaf && !sameChain,
	}

	for _, name := range coveredBy(leaf) {
		if newLeaf.VerifyHostname(name) != nil {
			result.LostNames = append(result.LostNames, name)
		}
	}

	// The product verifies the chain when the certificate starts, today at
	// the earliest. Whether a presented certificate may be registered ahead
	// depends on the other certificates of each object: the product tells it
	// object by object.
	at := now
	if now.Before(newLeaf.NotBefore) {
		at = newLeaf.NotBefore
	}

	started := levelOK

	switch {
	case at.Before(startOf(next)):
		started = levelBlock
	case now.Before(newLeaf.NotBefore):
		started = pick(role == RolePresented, levelInfo, levelBlock)
	}

	result.add(checkSame, pick(sameChain, levelBlock, levelOK))
	result.add(checkExpired, pick(at.After(endOf(next)), levelBlock, levelOK))
	result.add(checkStarted, started)
	result.add(checkNames, pick(len(result.LostNames) > 0, levelWarn, levelOK))
	result.add(checkExpiry, pick(result.Gain < 0, levelWarn, levelOK))
	result.add(checkKeyType, pick(leaf.PublicKeyAlgorithm != newLeaf.PublicKeyAlgorithm, levelWarn, levelOK))

	return result
}

// coveredBy lists what a certificate stands for: its names, then its
// addresses, as the sheet of the certificate shows them.
func coveredBy(cert *x509.Certificate) []string {
	covered := slices.Clone(cert.DNSNames)

	for _, ip := range cert.IPAddresses {
		covered = append(covered, ip.String())
	}

	return covered
}

// endOf is when a chain stops being valid: the nearest end of its
// certificates.
func endOf(chain []*x509.Certificate) time.Time {
	end := chain[0].NotAfter

	for _, cert := range chain[1:] {
		if cert.NotAfter.Before(end) {
			end = cert.NotAfter
		}
	}

	return end
}

// startOf is when a chain becomes valid: the latest start of its
// certificates.
func startOf(chain []*x509.Certificate) time.Time {
	start := chain[0].NotBefore

	for _, cert := range chain[1:] {
		if cert.NotBefore.After(start) {
			start = cert.NotBefore
		}
	}

	return start
}
