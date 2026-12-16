package backend

import (
	"testing"
	"time"

	"github.com/gorilla/mux"
	"github.com/stretchr/testify/assert"

	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/handlers/certinfo"
	"code.waarp.fr/apps/gateway/gateway/pkg/conf"
	"code.waarp.fr/apps/gateway/gateway/pkg/database/dbtest"
	"code.waarp.fr/apps/gateway/gateway/pkg/utils/testhelpers"
)

// The web interface judges the certificates by the thresholds of the
// configuration of the node, from its start.
func TestRouterSetsTheExpiryThresholdsOfTheConfiguration(t *testing.T) {
	const day = 24 * time.Hour

	t.Cleanup(func() { certinfo.SetThresholds(certinfo.DefaultThresholds()) })

	db := dbtest.TestDatabase(t)
	db.Config.Certificates = conf.CertificatesConfig{ExpiryWarningDays: 45, ExpiryNoticeDays: 120}

	MakeRouter(mux.NewRouter(), db, testhelpers.GetTestLogger(t))
	assert.Equal(t, certinfo.Thresholds{Warning: 45 * day, Notice: 120 * day}, certinfo.CurrentThresholds())

	// A configuration that sets none: the default ones.
	MakeRouter(mux.NewRouter(), dbtest.TestDatabase(t), testhelpers.GetTestLogger(t))
	assert.Equal(t, certinfo.DefaultThresholds(), certinfo.CurrentThresholds())
}
