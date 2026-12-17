package model

import (
	"context"
	"fmt"
	"strings"

	"code.waarp.fr/apps/gateway/gateway/pkg/database"
	"code.waarp.fr/apps/gateway/gateway/pkg/logging/log"
)

// ValidTasks is a list of all the tasks known by the gateway.
//
//nolint:gochecknoglobals // global var is used by design
var ValidTasks = map[string]func() TaskRunner{}

func GetTaskRunner(typ string) TaskRunner {
	getter, ok := ValidTasks[typ]
	if !ok {
		return nil
	}

	return getter()
}

// ConditionValidator tells whether a task may hold a condition (nil when it
// may). The tasks package sets it: it knows the markers a condition reads.
//
//nolint:gochecknoglobals // global var is used by design, as ValidTasks
var ConditionValidator func(condition string) error

// TaskValidator is an optional interface which can be implemented by task
// executors (alongside TaskRunner). This interface can be implemented if the
// task's arguments need to be checked before executing the task.
type TaskValidator interface {
	// Validate validates the task parameters.
	Validate(args map[string]string) error
}

type TaskValidatorDB interface {
	// ValidateDB validates the task parameters
	ValidateDB(db database.ReadAccess, params map[string]string) error
}

// TaskRunner is the interface which represents a task. All tasks executors must
// implement this interface in order for the tasks.Runner to be able to execute
// them.
type TaskRunner interface {
	// Run executes the task.
	Run(ctx context.Context, params map[string]string, db *database.DB,
		logger *log.Logger, transCtx *TransferContext, remote any) error
}

// Chain represents the valid chains for a task entry.
type Chain string

const (
	ChainPre   Chain = "PRE"   // ChainPre is the chain for pre transfer tasks.
	ChainPost  Chain = "POST"  // ChainPost is the chain for post transfer tasks.
	ChainError Chain = "ERROR" // ChainError is the chain for error transfer tasks.
)

// Task represents one record of the 'tasks' table.
type Task struct {
	RuleID int64       `gorm:"column:rule_id"`
	Chain  Chain       `gorm:"column:chain"`
	Rank   int8        `gorm:"column:rank"`
	Type   string      `gorm:"column:type"`
	Args   Map[string] `gorm:"column:args;serializer:json"`

	// Condition is the optional expression evaluated before the task: the
	// task runs when it is true, it is skipped when it is false. Empty, the
	// task always runs.
	Condition string `gorm:"column:run_condition"`
}

// At returns the task placed at another rank, chain or rule: what the task
// does (its type, its arguments, its condition) is kept, where it stands
// changes. Every copy of a task goes through it, so that nothing a task
// holds is left behind.
func (t *Task) At(ruleID int64, chain Chain, rank int8) *Task {
	placed := *t
	placed.RuleID, placed.Chain, placed.Rank = ruleID, chain, rank

	return &placed
}

func (*Task) TableName() string   { return TableTasks }
func (*Task) Appellation() string { return NameTask }

func (t *Task) validateTasks(db database.ReadAccess) error {
	if t.Chain != ChainPre && t.Chain != ChainPost && t.Chain != ChainError {
		return database.NewValidationErrorf("%q is not a valid task chain", t.Chain)
	}

	if len(t.Args) == 0 {
		t.Args = map[string]string{}
	}

	runner := GetTaskRunner(t.Type)
	if runner == nil {
		return database.NewValidationErrorf("%q is not a valid task Type", t.Type)
	}

	if err := t.validateCondition(); err != nil {
		return err
	}

	switch validator := runner.(type) {
	case TaskValidator:
		if err := validator.Validate(t.Args); err != nil {
			return database.NewValidationErrorf("invalid task: %w", err)
		}
	case TaskValidatorDB:
		if err := validator.ValidateDB(db, t.Args); err != nil {
			if database.IsInternalError(err) {
				return fmt.Errorf("task validation failed: %w", err)
			}

			return database.NewValidationErrorf("invalid task: %w", err)
		}
	default:
	}

	return nil
}

// validateCondition refuses a condition that cannot be read; the spaces
// around a condition are not kept (emptying a condition is having none).
func (t *Task) validateCondition() error {
	t.Condition = strings.TrimSpace(t.Condition)

	return CheckCondition(t.Condition)
}

// CheckCondition tells whether a task may hold a condition, the spaces around
// it removed (nil when it may; an empty one is having none). A condition that
// nothing can check is refused: it is never stored unchecked. The refusal is
// a validation error, the one of the task that would hold it.
func CheckCondition(condition string) error {
	condition = strings.TrimSpace(condition)
	if condition == "" {
		return nil
	}

	if ConditionValidator == nil {
		return database.NewValidationError("the task conditions cannot be checked")
	}

	if err := ConditionValidator(condition); err != nil {
		return database.WrapAsValidationError(err)
	}

	return nil
}

// BeforeWrite checks if the new `Task` entry is valid and can be
// inserted in the database.
func (t *Task) BeforeWrite(db database.Access) error {
	if n, err := db.Count(&Rule{}).Where("id=?", t.RuleID).Run(); err != nil {
		return fmt.Errorf("failed to check for parrent rule: %w", err)
	} else if n < 1 {
		return database.NewValidationErrorf("no rule found with ID %d", t.RuleID)
	}

	if err := t.validateTasks(db); err != nil {
		return err
	}

	if n, err := db.Count(t).Where("rule_id=? AND chain=? AND rank=?", t.RuleID,
		t.Chain, t.Rank).Run(); err != nil {
		return fmt.Errorf("failed to check for duplicate tasks: %w", err)
	} else if n > 0 {
		return database.NewValidationErrorf("rule %d already has a %s-task at rank %d",
			t.RuleID, strings.ToLower(string(t.Chain)), t.Rank)
	}

	return nil
}
