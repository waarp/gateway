package utils

import (
	"crypto/x509"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestValidAt(t *testing.T) {
	t.Parallel()

	start := time.Date(2030, time.March, 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(1, 0, 0)
	cert := &x509.Certificate{NotBefore: start, NotAfter: end}

	assert.False(t, ValidAt(cert, start.Add(-time.Second)), "before the validity starts")
	assert.True(t, ValidAt(cert, start), "the first instant of the validity")
	assert.True(t, ValidAt(cert, end), "the last instant of the validity")
	assert.False(t, ValidAt(cert, end.Add(time.Second)), "after the validity ends")
	assert.False(t, ValidAt(nil, start), "no certificate")
}
