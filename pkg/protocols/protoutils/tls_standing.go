package protoutils

import (
	"bytes"
	"crypto/x509"
	"slices"
	"time"

	"code.waarp.fr/apps/gateway/gateway/pkg/utils"
)

// Standing is what the TLS layer does of a certificate among the certificates
// of the object that presents it.
type Standing int

const (
	// StandingUnknown is the standing of a certificate that cannot be read.
	StandingUnknown Standing = iota
	// StandingPresented is the standing of the certificate in force the
	// object presents first for its key type.
	StandingPresented
	// StandingPresentedForLack is the standing of the certificate the object
	// presents first for its key type though it is not in force, as none is.
	StandingPresentedForLack
	// StandingAlternate is the standing of a certificate in force that
	// another one of its key type comes before, and that is still presented
	// to the peers that one does not suit.
	StandingAlternate
	// StandingReplaced is the standing of a certificate in force that
	// another one of its key type took over, for every peer it suited.
	StandingReplaced
	// StandingUpcoming is the standing of a certificate whose validity has
	// not started.
	StandingUpcoming
	// StandingExpired is the standing of a certificate whose validity ended.
	StandingExpired
)

// Side is the end of a connection an object presents its certificates from:
// the peer does not choose among them the same way on each.
type Side int

const (
	// ServerSide is the side of a server: the client asks for a name.
	ServerSide Side = iota
	// ClientSide is the side of a remote account: the server names the
	// authorities it accepts.
	ClientSide
)

// takeOver tells whether the certificates that come before another one, of
// its key type, suit together every peer that one suits. A server presents
// the first certificate that covers the name the client asks for; a client,
// the first one issued by an authority the server accepts. The standing is
// judged on the names and on the issuer of the certificate alone: not on the
// signature schemes a peer supports for a key type, nor on the intermediates
// recorded with a certificate.
func (s Side) takeOver(before []*x509.Certificate, other *x509.Certificate) bool {
	if s == ClientSide {
		return slices.ContainsFunc(before, func(first *x509.Certificate) bool {
			return bytes.Equal(first.RawIssuer, other.RawIssuer)
		})
	}

	for _, name := range other.DNSNames {
		if !slices.ContainsFunc(before, func(first *x509.Certificate) bool {
			return first.VerifyHostname(name) == nil
		}) {
			return false
		}
	}

	return true
}

// Standings gives the standing at the given time of each certificate of an
// object, given in the order of their registration. It follows the order the
// TLS layer presents them in, for one key type: among the certificates of
// that type the peer may still receive one that is not the first, when the
// first does not suit it.
func Standings(leafs []*x509.Certificate, now time.Time, side Side) []Standing {
	order := make([]int, len(leafs))
	for i := range order {
		order[i] = i
	}

	inForceFirst(order, func(i int) *x509.Certificate { return leafs[i] }, now)

	standings := make([]Standing, len(leafs))
	firsts := map[x509.PublicKeyAlgorithm]int{}
	before := map[x509.PublicKeyAlgorithm][]*x509.Certificate{}

	for _, i := range order {
		leaf := leafs[i]
		if leaf == nil {
			continue
		}

		first, preceded := firsts[leaf.PublicKeyAlgorithm]
		inForce := utils.ValidAt(leaf, now)

		switch {
		case !preceded && inForce:
			standings[i] = StandingPresented
		case !preceded:
			standings[i] = StandingPresentedForLack
		case leaf.Equal(leafs[first]):
			standings[i] = standings[first] // registered twice
		case inForce && side.takeOver(before[leaf.PublicKeyAlgorithm], leaf):
			standings[i] = StandingReplaced
		case inForce:
			standings[i] = StandingAlternate
		case now.Before(leaf.NotBefore):
			standings[i] = StandingUpcoming
		default:
			standings[i] = StandingExpired
		}

		if !preceded {
			firsts[leaf.PublicKeyAlgorithm] = i
		}

		before[leaf.PublicKeyAlgorithm] = append(before[leaf.PublicKeyAlgorithm], leaf)
	}

	return standings
}
