package common

import (
	"strings"

	"code.waarp.fr/lib/gui"

	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/constants"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
)

// navEntry is a screen of the sidebar. It is shown to a user who holds the
// right the server requires to read the page, so that the sidebar never
// leads to a refusal; the server checks that right again on the page.
type navEntry struct {
	menu string // constants.SidebarMenu*
	icon string // icon of the kit sprite
	key  string // catalogue key of the label
	path string // path of the page under the web interface prefix
	// perm is the right required to read the page; zero for any authenticated
	// user, or for a page that opens with one of several rights (opens).
	perm model.PermsMask
}

// navGroup is a collapsible section of the sidebar.
type navGroup struct {
	section string // constants.SidebarSection*
	key     string // catalogue key of the title
	entries []navEntry
}

// navKeyPrefix prefixes the catalogue keys of the screen map; the rest of a
// key names the screen (ScreenEntry.Key), for the pages that say more about
// a screen (the home page).
const navKeyPrefix = "nav."

// navigation is the screen map of the web interface, in the order of the
// glossary. Every screen has an icon of its own: the rail of the collapsed
// sidebar shows nothing else.
func navigation() []navGroup {
	return []navGroup{
		{section: constants.SidebarSectionConnection, key: "nav.connections", entries: []navEntry{
			{constants.SidebarMenuServers, "server", "nav.servers", "/servers", model.PermServersRead},
			{constants.SidebarMenuClients, "arrows", "nav.clients", "/clients", model.PermServersRead},
			{constants.SidebarMenuPartners, "globe", "nav.partners", "/partners", model.PermPartnersRead},
		}},
		{section: constants.SidebarSectionTreatments, key: "nav.treatments", entries: []navEntry{
			{constants.SidebarMenuRules, "list", "nav.rules", "/rules", model.PermRulesRead},
			{constants.SidebarMenuWatchers, "eye", "nav.watchers", "/watchers", model.PermServersRead},
			{constants.SidebarMenuCryptoKeys, "key", "nav.keys", "/keys", model.PermAdminRead},
			{constants.SidebarMenuSMTPCreds, "at", "nav.smtp", "/smtp", model.PermRulesRead},
			{constants.SidebarMenuEmailTemplates, "envelope", "nav.email_templates", "/email-templates", model.PermRulesRead},
		}},
		{section: constants.SidebarSectionMonitoring, key: "nav.supervision", entries: []navEntry{
			{constants.SidebarMenuDashboard, "gauge", "nav.dashboard", "/dashboard", 0},
			{constants.SidebarMenuStatus, "pulse", "nav.services", "/services", 0},
			{constants.SidebarMenuTransfers, "clock", "nav.transfers", "/transfers", model.PermTransfersRead},
			{constants.SidebarMenuCertificates, "lock", "nav.certificates", "/certificates", 0},
		}},
		{section: constants.SidebarSectionAdministration, key: "nav.administration", entries: []navEntry{
			{constants.SidebarMenuUsers, "users", "nav.users", "/users", model.PermUsersRead},
			{
				constants.SidebarMenuAuthorities, "shield", "nav.authorities", "/authorities",
				model.PermAdminRead,
			},
			{constants.SidebarMenuClouds, "cloud", "nav.clouds", "/clouds", model.PermAdminRead},
			{constants.SidebarMenuSNMP, "chart", "nav.snmp", "/snmp", model.PermAdminRead},
			{
				constants.SidebarMenuOverrides, "sliders", "nav.overrides", "/overrides",
				model.PermAdminRead,
			},
			{constants.SidebarMenuConfig, "download", "nav.config", "/config", model.PermAdminRead},
		}},
	}
}

// certificateReaders are the rights that open the "Certificates" screen, any
// one of them: it lists the certificates of the servers, of the partners and
// of the authorities, and a user who may read none of them would see nothing.
func certificateReaders() []model.PermsMask {
	return []model.PermsMask{model.PermServersRead, model.PermPartnersRead, model.PermAdminRead}
}

// CanReadCertificates tells whether a user may open the "Certificates"
// screen: the router, the sidebar and the dashboard cell that leads to it
// ask the same question.
func CanReadCertificates(perms model.PermsMask) bool {
	return perms.HasPermission(certificateReaders()...)
}

// opens tells whether the rights of a user open the page of the entry.
func (e *navEntry) opens(perms model.PermsMask) bool {
	if e.menu == constants.SidebarMenuCertificates {
		return CanReadCertificates(perms)
	}

	return perms.HasPermission(e.perm)
}

// ScreenEntry is a screen of the web interface the user may read, as the
// screen map gives it: the sidebar and the home page build on it, so that
// both show the same screens with the same rights.
type ScreenEntry struct {
	Section  string // constants.SidebarSection*
	Menu     string // constants.SidebarMenu*
	Key      string // name of the screen in the catalogue keys ("servers" for "nav.servers")
	Icon     string
	LabelKey string // catalogue key of the label
	URL      string
}

// ScreenSection is a section of the screen map with the screens the user
// may read; a section left without any screen is not listed.
type ScreenSection struct {
	Key      string // constants.SidebarSection*
	TitleKey string // catalogue key of the title
	Screens  []ScreenEntry
}

// Screens lists the screens the user may read, by section, in the order of
// the sidebar.
func Screens(perms model.PermsMask) []ScreenSection {
	groups := navigation()
	sections := make([]ScreenSection, 0, len(groups))

	for _, group := range groups {
		section := ScreenSection{Key: group.section, TitleKey: group.key}

		for _, entry := range group.entries {
			if !entry.opens(perms) {
				continue
			}

			section.Screens = append(section.Screens, ScreenEntry{
				Section:  group.section,
				Menu:     entry.menu,
				Key:      strings.TrimPrefix(entry.key, navKeyPrefix),
				Icon:     entry.icon,
				LabelKey: entry.key,
				URL:      WebuiURL(entry.path),
			})
		}

		if len(section.Screens) > 0 {
			sections = append(sections, section)
		}
	}

	return sections
}

// makeNav builds the sidebar of a user: the entries the user may read, the
// active one marked, without the sections left empty.
func makeNav(translate gui.Translator, perms model.PermsMask, section, menu string) []gui.NavGroup {
	sections := Screens(perms)
	nav := make([]gui.NavGroup, 0, len(sections))

	for _, s := range sections {
		items := make([]gui.NavItem, 0, len(s.Screens))

		for _, screen := range s.Screens {
			items = append(items, gui.NavItem{
				Icon:    screen.Icon,
				Label:   translate(screen.LabelKey),
				URL:     screen.URL,
				Current: screen.Section == section && screen.Menu == menu,
			})
		}

		nav = append(nav, gui.NavGroup{Key: s.Key, Title: translate(s.TitleKey), Items: items})
	}

	return nav
}
