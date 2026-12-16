package conf

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func parseCertificates(t *testing.T, content string) (*ServerConfig, error) {
	t.Helper()

	file := filepath.Join(t.TempDir(), "gatewayd.ini")
	require.NoError(t, os.WriteFile(file, []byte(content), 0o600))

	return ParseServerConfig(file)
}

func TestCertificatesConfigDefaults(t *testing.T) {
	// A configuration file written before the [certificates] section existed.
	config, err := parseCertificates(t, "[log]\nLevel = INFO\n")
	require.NoError(t, err)

	assert.Equal(t, CertificatesConfig{ExpiryWarningDays: 30, ExpiryNoticeDays: 90}, config.Certificates)
}

func TestCertificatesConfigReadsTheThresholds(t *testing.T) {
	config, err := parseCertificates(t, "[certificates]\nExpiryWarningDays = 45\nExpiryNoticeDays = 120\n")
	require.NoError(t, err)

	assert.Equal(t, CertificatesConfig{ExpiryWarningDays: 45, ExpiryNoticeDays: 120}, config.Certificates)
}

// What is not a number is refused by the reader of the file, with its line.
func TestCertificatesConfigRefusesWhatIsNoNumber(t *testing.T) {
	for name, content := range map[string]string{
		"a negative number": "[certificates]\nExpiryWarningDays = -3\n",
		"a text":            "[certificates]\nExpiryNoticeDays = soon\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := parseCertificates(t, content)
			require.Error(t, err)
		})
	}
}

func TestCertificatesConfigReadsTheLongestThresholds(t *testing.T) {
	config, err := parseCertificates(t, "[certificates]\nExpiryWarningDays = 3649\nExpiryNoticeDays = 3650\n")
	require.NoError(t, err)

	assert.Equal(t, CertificatesConfig{ExpiryWarningDays: 3649, ExpiryNoticeDays: 3650}, config.Certificates)
}

func TestCertificatesConfigRefusesWhatIsNoThreshold(t *testing.T) {
	for name, content := range map[string]string{
		"a warning of no day":                "[certificates]\nExpiryWarningDays = 0\n",
		"a notice of no day":                 "[certificates]\nExpiryNoticeDays = 0\n",
		"a notice not above the warning":     "[certificates]\nExpiryWarningDays = 90\nExpiryNoticeDays = 90\n",
		"a notice beyond ten years":          "[certificates]\nExpiryNoticeDays = 999999\n",
		"thresholds beyond ten years":        "[certificates]\nExpiryWarningDays = 200000\nExpiryNoticeDays = 200001\n",
		"a warning above the default notice": "[certificates]\nExpiryWarningDays = 100\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := parseCertificates(t, content)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "Expiry", "the reason names the option")
		})
	}
}
