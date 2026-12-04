package transfers

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/common"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
)

func TestInfoKeyLabel(t *testing.T) {
	t.Parallel()

	for _, lang := range []string{"fr", "en"} {
		t.Run(lang, func(t *testing.T) {
			t.Parallel()

			catalog := common.NewShell().Catalog()
			translator := catalog.Translator(lang)

			for _, key := range model.ReservedInfoKeys.Iter() {
				t.Run(key.Name, func(t *testing.T) {
					t.Parallel()

					label := infoKeyPrefix + key.Name
					require.NotEmpty(t, label)

					translation := translator(label)
					assert.False(t, strings.HasPrefix(translation, "¿"))
				})
			}
		})
	}
}
