package backup

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var _ importFile = &testImportFile{}

type testImportFile struct {
	*bytes.Buffer
}

func (*testImportFile) Name() string { return "test.yaml" }

func TestImportWarnings(t *testing.T) {
	t.Parallel()

	file := &testImportFile{bytes.NewBufferString(`
locals:
- name: test_server
  protocol: test_protocol
  address: localhost:0
  credentials:
  - type: password
    value: ""
  accounts: 
  - login: test_local_account
    password: ""
remotes:
- name: test_partner
  protocol: test_protocol
  address: localhost:1
  credentials:
  - type: password
    value: ""
  accounts: 
  - login: test_remote_account
    password: ""
`)}

	_, warnings, err := ParseData(file)
	require.NoError(t, err)

	require.Len(t, warnings, 4)
	assert.Contains(t, warnings[0].String(), `Importing server "test_server" with an explicitly empty password.`)
	assert.Contains(t, warnings[1].String(), `Importing local account "test_local_account" `+
		`on server "test_server" with an explicitly empty password.`)
	assert.Contains(t, warnings[2].String(), `Importing partner "test_partner" with an explicitly empty password.`)
	assert.Contains(t, warnings[3].String(), `Importing remote account "test_remote_account" `+
		`on partner "test_partner" with an explicitly empty password.`)
}
