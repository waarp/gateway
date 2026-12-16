package certinfo

import (
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"code.waarp.fr/apps/gateway/gateway/pkg/conf"
)

func TestThresholdsFollowTheLifeOfTheCertificate(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	rule := DefaultThresholds()

	// The state on the n-th day of a certificate of that many days, at noon.
	on := func(life, nth int) string {
		return rule.Judge(start, start.Add(time.Duration(life)*day), start.Add(time.Duration(nth-1)*day+12*time.Hour))
	}

	for _, c := range []struct {
		name      string
		life, nth int
		want      string
	}{
		{"398 days, 31 days before the end", 398, 367, ExpiryLater},
		{"398 days, 30 days before the end", 398, 369, ExpirySoon},
		{"398 days, 91 days before the end", 398, 307, ExpiryValid},
		{"398 days, 89 days before the end", 398, 309, ExpiryLater},
		{"398 days, the day after", 398, 399, ExpiryExpired},
		{"90 days, its first day", 90, 1, ExpiryValid},
		{"90 days, its 30th day", 90, 30, ExpiryValid},
		{"90 days, its 31st day", 90, 31, ExpiryLater},
		{"90 days, its 60th day", 90, 60, ExpiryLater},
		{"90 days, its 61st day", 90, 61, ExpirySoon},
		{"47 days, its first day", 47, 1, ExpiryValid},
		{"47 days, its 15th day", 47, 15, ExpiryValid},
		{"47 days, its 17th day", 47, 17, ExpiryLater},
		{"47 days, its 31st day", 47, 31, ExpiryLater},
		{"47 days, its 32nd day", 47, 32, ExpirySoon},
	} {
		assert.Equal(t, c.want, on(c.life, c.nth), c.name)
	}

	// A certificate of more than a century: its shares are counted without
	// running over.
	old := time.Date(1870, time.January, 1, 0, 0, 0, 0, time.UTC)
	assert.Equal(t, ExpiryLater, rule.Judge(old, start.Add(60*day), start))
	assert.Equal(t, ExpirySoon, rule.Judge(old, start.Add(10*day), start))

	// A certificate that ends before it starts has no lifetime to follow.
	assert.Equal(t, ExpirySoon, rule.Judge(start.Add(20*day), start.Add(10*day), start))

	// Without a start, the thresholds stand as they are set.
	end := start.Add(40 * day)
	assert.Equal(t, ExpiryLater, rule.Judge(time.Time{}, end, end.Add(-31*day)))
	assert.Equal(t, ExpirySoon, rule.Judge(time.Time{}, end, end.Add(-29*day)))
}

func TestThresholdsOfTheConfiguration(t *testing.T) {
	t.Parallel()

	// The default thresholds are those the configuration file is read with.
	inFile := func(field string) time.Duration {
		tag, found := reflect.TypeFor[conf.CertificatesConfig]().FieldByName(field)
		require.True(t, found, field)

		days, err := strconv.Atoi(tag.Tag.Get("default"))
		require.NoError(t, err, field)

		return time.Duration(days) * day
	}

	assert.Equal(t, Thresholds{Warning: inFile("ExpiryWarningDays"), Notice: inFile("ExpiryNoticeDays")},
		DefaultThresholds())

	assert.Equal(t, Thresholds{Warning: 30 * day, Notice: 90 * day}, DefaultThresholds())
	assert.Equal(t, Thresholds{Warning: 45 * day, Notice: 120 * day},
		ThresholdsOf(&conf.CertificatesConfig{ExpiryWarningDays: 45, ExpiryNoticeDays: 120}))
	// A configuration built without its file holds no threshold.
	assert.Equal(t, DefaultThresholds(), ThresholdsOf(&conf.CertificatesConfig{}))
	assert.Equal(t, DefaultThresholds(), ThresholdsOf(nil))
	// Nor does it bound them: thresholds no file would be read with give the
	// default ones as well.
	assert.Equal(t, DefaultThresholds(), ThresholdsOf(&conf.CertificatesConfig{
		ExpiryWarningDays: 30, ExpiryNoticeDays: conf.MaxExpiryThresholdDays + 1,
	}))
	assert.Equal(t, DefaultThresholds(), ThresholdsOf(&conf.CertificatesConfig{
		ExpiryWarningDays: 200000, ExpiryNoticeDays: 100,
	}))
}

func TestExpiryOfASheetFollowsTheThresholdsInForce(t *testing.T) {
	echo := func(key string, _ ...any) string { return key }
	start := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	short := Info{NotBefore: start, NotAfter: start.Add(47 * day)}

	// 27 days before its end, in the first two thirds of its life.
	assert.Equal(t, StateOK, short.Expiry(echo, start.Add(20*day)).State)
	assert.Equal(t, StateWarn, short.Expiry(echo, start.Add(40*day)).State)

	long := Info{NotBefore: start, NotAfter: start.Add(398 * day)}
	assert.Equal(t, StateOK, long.Expiry(echo, long.NotAfter.Add(-40*day)).State)

	SetThresholds(Thresholds{Warning: 45 * day, Notice: 120 * day})
	t.Cleanup(func() { SetThresholds(DefaultThresholds()) })

	assert.Equal(t, StateWarn, long.Expiry(echo, long.NotAfter.Add(-40*day)).State)
}
