package dashboard

import (
	"fmt"
	"time"

	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/handlers/certs"
	"code.waarp.fr/apps/gateway/gateway/pkg/database"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
)

// The owners of a certificate, as the strip names them.
const (
	ownerServer    = "server"
	ownerPartner   = "partner"
	ownerAccount   = "account"
	ownerAuthority = "authority"
)

// certSummary sums up the certificates of the node: how many there
// are, how many are expired, how many are reported as expiring (certinfo.Thresholds),
// and those ones, the soonest first. Unread says they could not be read
// (a value the base cannot decipher, for instance): the cell says so, the
// other figures stand.
type certSummary struct {
	Total, Expired, Expiring int
	Items                    []certItem
	Unread                   bool
}

// certItem is a certificate about to expire, or expired: who holds it and
// when it ends.
type certItem struct {
	Holders  []certHolder // the objects that hold it, in the order of the inventory
	NotAfter time.Time
	Expired  bool
}

// certHolder is an object that holds a certificate, as the strip names it.
type certHolder struct {
	Owner string // ownerServer, ownerPartner, ownerAccount, ownerAuthority
	Name  string
	// Right is the right a user needs to read the holder: the strip names it
	// to those who have it only.
	Right model.PermsMask
	// Ends is the end of the chain the holder records with the certificate.
	Ends time.Time
}

// holderFor is the first holder a user may read among those whose chain ends
// on the date of the item: another holder may record the same certificate
// with a chain that lasts. False when they may read none.
func (i *certItem) holderFor(perms model.PermsMask) (certHolder, bool) {
	for _, holder := range i.Holders {
		if perms.HasPermission(holder.Right) && holder.Ends.Equal(i.NotAfter) {
			return holder, true
		}
	}

	return certHolder{}, false
}

// readCerts sums up the certificates of the node, each counted once per role
// whatever the number of objects that hold it, and judged at now on the end
// of its chain, by the rule of the sheets. It reads them as the "Certificates" screen does.
func readCerts(db *database.DB, now time.Time) (certSummary, error) {
	var sum certSummary

	list, err := certs.Read(db)
	if err != nil {
		return sum, fmt.Errorf("failed to list the certificates: %w", err)
	}

	sum.Total = len(list)

	// The list comes with the nearest expiry first.
	for i := range list {
		state := list[i].State(now)
		if state != certs.StateExpired && state != certs.StateSoon {
			continue
		}

		item := certItem{NotAfter: list[i].Expires}
		for j := range list[i].Uses {
			use := &list[i].Uses[j]
			item.Holders = append(item.Holders,
				certHolder{Owner: ownerOf(use.Kind), Name: use.Name, Right: use.ReadRight(), Ends: use.Expires})
		}

		if state == certs.StateExpired {
			sum.Expired++
			item.Expired = true
		} else {
			sum.Expiring++
		}

		sum.Items = append(sum.Items, item)
	}

	return sum, nil
}

// ownerOf names the holder of a certificate as the strip does: both kinds of
// accounts are accounts.
func ownerOf(kind string) string {
	switch kind {
	case certs.KindServer:
		return ownerServer
	case certs.KindPartner:
		return ownerPartner
	case certs.KindAuthority:
		return ownerAuthority
	default:
		return ownerAccount
	}
}
