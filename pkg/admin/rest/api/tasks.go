package api

// Task is the JSON representation of a rule task in requests made to
// the REST interface.
type Task struct {
	Type string            `json:"type" yaml:"type"`
	Args map[string]string `json:"args,omitempty" yaml:"args,omitempty"`

	// Condition is the expression which must hold for the task to be
	// executed. A task without a condition is always executed.
	Condition string `json:"condition,omitempty" yaml:"condition,omitempty"`
}
