package api

// OutImportResult is the body of the response to an import of the
// configuration when the import has warnings. An import without warning has
// no body.
type OutImportResult struct {
	Warnings []OutImportWarning `json:"warnings"`
}

// OutImportWarning is one entry of the file the import left aside, or took
// with a reservation. It names the entry and never carries its value.
type OutImportWarning struct {
	// Reason is the code of the warning ("expired_certificate",
	// "empty_password").
	Reason string `json:"reason"`
	// Target is the category of the file the entry belongs to.
	Target string `json:"target"`
	// Kind is the kind of the object that owns the entry ("server",
	// "partner", "local_account", "remote_account"), Owner its name, and
	// Parent the server or the partner of an account.
	Kind   string `json:"kind"`
	Owner  string `json:"owner"`
	Parent string `json:"parent,omitempty"`
	// Entry is the name of the entry, when the warning is about one entry of
	// the object.
	Entry string `json:"entry,omitempty"`
	// Message is the warning in plain English.
	Message string `json:"message"`
}
