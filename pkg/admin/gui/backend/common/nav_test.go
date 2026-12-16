package common

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"

	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/constants"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
)

// listed tells whether the screen map of a user holds a screen.
func listed(perms model.PermsMask, menu string) bool {
	return slices.ContainsFunc(Screens(perms), func(section ScreenSection) bool {
		return slices.ContainsFunc(section.Screens, func(screen ScreenEntry) bool { return screen.Menu == menu })
	})
}

// The certificates screen lists the certificates of the servers, of the
// partners and of the authorities: one of these rights opens it, and the
// sidebar does not lead there without any.
func TestCertificatesScreenNeedsOneOfItsRights(t *testing.T) {
	t.Parallel()

	for _, perms := range []model.PermsMask{model.PermServersRead, model.PermPartnersRead, model.PermAdminRead} {
		assert.True(t, listed(perms, constants.SidebarMenuCertificates))
		assert.True(t, CanReadCertificates(perms))
	}

	for _, perms := range []model.PermsMask{0, model.PermTransfersRead | model.PermRulesRead | model.PermUsersRead} {
		assert.False(t, listed(perms, constants.SidebarMenuCertificates))
		assert.False(t, CanReadCertificates(perms))
	}

	assert.True(t, listed(0, constants.SidebarMenuDashboard), "a screen without a right stays open to all")
}

// The rail of the collapsed sidebar shows the icons alone: every screen has
// one of its own.
func TestNavigationIconsAreDistinct(t *testing.T) {
	t.Parallel()

	screens := map[string]string{}

	for _, group := range navigation() {
		for _, entry := range group.entries {
			assert.NotContains(t, screens, entry.icon, "the icon of %s is also the icon of %s", entry.key, screens[entry.icon])
			screens[entry.icon] = entry.key
		}
	}
}
