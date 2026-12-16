package certs

import "time"

// SetNow fixes the clock the states are judged at.
func (h *Handlers) SetNow(now func() time.Time) { h.now = now }
