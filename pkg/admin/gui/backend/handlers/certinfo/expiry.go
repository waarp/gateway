package certinfo

import (
	"sync/atomic"
	"time"

	"code.waarp.fr/apps/gateway/gateway/pkg/conf"
)

// How near the end of a certificate is, from the most urgent: the one rule
// of every page that judges a certificate.
const (
	ExpiryExpired = "expired"
	ExpirySoon    = "soon"  // reported as expiring
	ExpiryLater   = "later" // its renewal is to plan for
	ExpiryValid   = "valid"
)

const (
	day = 24 * time.Hour

	defaultWarningDays = 30
	defaultNoticeDays  = 90

	// The share of its lifetime a certificate spends before each threshold
	// may reach it: the first third without a word, the first two thirds
	// without a warning.
	lifeShare = 3
)

// Thresholds are the delays before its end from which a certificate is
// reported: Warning as expiring, Notice, the longer one, as to renew.
type Thresholds struct {
	Warning, Notice time.Duration
}

// DefaultThresholds are those of a configuration that sets none.
func DefaultThresholds() Thresholds {
	return Thresholds{Warning: defaultWarningDays * day, Notice: defaultNoticeDays * day}
}

// ThresholdsOf reads the thresholds of the configuration. One that holds none
// (built without its file, which sets the defaults and refuses a threshold of
// no day, out of order or beyond its bound) gives the default ones.
func ThresholdsOf(config *conf.CertificatesConfig) Thresholds {
	if config == nil || config.ExpiryWarningDays == 0 ||
		config.ExpiryNoticeDays <= config.ExpiryWarningDays ||
		config.ExpiryNoticeDays > conf.MaxExpiryThresholdDays {
		return DefaultThresholds()
	}

	return Thresholds{
		Warning: time.Duration(config.ExpiryWarningDays) * day,
		Notice:  time.Duration(config.ExpiryNoticeDays) * day,
	}
}

// Judge says how near the end of a certificate valid from start to end is at
// now. A threshold never covers more than its share of the lifetime: a
// certificate of a few weeks is not reported from its first day. Without a
// start, the thresholds stand as they are set.
func (t Thresholds) Judge(start, end, now time.Time) string {
	warning, notice := t.Warning, t.Notice

	if life := end.Sub(start); !start.IsZero() && life > 0 {
		third := life / lifeShare
		warning = min(warning, third)
		notice = min(notice, life-third)
	}

	switch {
	case end.Before(now):
		return ExpiryExpired
	case end.Before(now.Add(warning)):
		return ExpirySoon
	case end.Before(now.Add(notice)):
		return ExpiryLater
	default:
		return ExpiryValid
	}
}

// The thresholds in force: those of the configuration of the node, set once
// when the web interface starts, as the pages that show a certificate are
// many and none of them owns the setting.
//
//nolint:gochecknoglobals // one setting of the process, read by every page
var inForce atomic.Pointer[Thresholds]

// SetThresholds sets the thresholds in force.
func SetThresholds(t Thresholds) { inForce.Store(&t) }

// CurrentThresholds are the thresholds in force, the default ones until some
// are set.
func CurrentThresholds() Thresholds {
	if t := inForce.Load(); t != nil {
		return *t
	}

	return DefaultThresholds()
}

// Judge says how near the end of a certificate is, by the thresholds in force.
func Judge(start, end, now time.Time) string {
	return CurrentThresholds().Judge(start, end, now)
}
