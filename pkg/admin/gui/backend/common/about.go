package common

import (
	"code.waarp.fr/lib/gui"

	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/constants"
	"code.waarp.fr/apps/gateway/gateway/pkg/version"
)

const (
	editorURL    = "https://www.waarp.fr"
	forumsURL    = "https://discuss.waarp.org/"
	contactEmail = "info@waarp.fr"
)

// About is the content of the "About" dialog of the account menu, and of
// the "About" page that stands in for it without JavaScript: the build of the
// gateway, the support and the licence sentences, the useful links.
func About(lang string, translate gui.Translator) *gui.About {
	return &gui.About{
		Version:   version.Num,
		Date:      version.Date,
		Revision:  version.Commit,
		EditorURL: editorURL,
		Support:   translate("about.support_text", "product", constants.AppName),
		License:   translate("about.license_text", "product", constants.AppName),
		Links: []gui.Link{
			{Label: translate("about.link_download", "product", constants.AppName), URL: constants.DLLink},
			{Label: translate("about.link_doc"), URL: constants.DocLink(lang)},
			{Label: translate("about.link_forums"), URL: forumsURL},
			{Label: translate("about.link_contact", "email", contactEmail), URL: "mailto:" + contactEmail},
		},
	}
}
