package model

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"code.waarp.fr/apps/gateway/gateway/pkg/database"
	"code.waarp.fr/apps/gateway/gateway/pkg/database/dbtest"
)

var errTestCondition = errors.New("unreadable condition")

func TestTaskConditionIsCheckedBeforeItIsWritten(t *testing.T) {
	// Not parallel: the test sets the validator of the conditions.
	previous := ConditionValidator
	t.Cleanup(func() { ConditionValidator = previous })

	ConditionValidator = func(condition string) error {
		if condition == "bad" {
			return errTestCondition
		}

		return nil
	}

	db := dbtest.TestDatabase(t)

	rule := Rule{Name: "rule1", IsSend: true, Path: "path"}
	require.NoError(t, db.Insert(&rule).Run())

	accepted := Task{RuleID: rule.ID, Chain: ChainPre, Rank: 0, Type: taskSuccess, Condition: "good"}
	require.NoError(t, db.Insert(&accepted).Run())

	var stored Task

	require.NoError(t, db.Get(&stored, "rule_id=? AND chain=? AND rank=?", rule.ID, ChainPre, 0).Run())
	assert.Equal(t, "good", stored.Condition, "the condition is kept with the task")

	refused := Task{RuleID: rule.ID, Chain: ChainPre, Rank: 1, Type: taskSuccess, Condition: "bad"}
	err := db.Insert(&refused).Run()

	var validation *database.ValidationError

	require.ErrorAs(t, err, &validation, "a condition that cannot be read is a validation error")
	assert.Contains(t, err.Error(), "unreadable condition")

	// Emptying the condition is having none; the spaces around one are not kept.
	spaced := Task{RuleID: rule.ID, Chain: ChainPost, Rank: 0, Type: taskSuccess, Condition: " \t "}
	require.NoError(t, db.Insert(&spaced).Run())
	assert.Empty(t, spaced.Condition)

	padded := Task{RuleID: rule.ID, Chain: ChainPost, Rank: 1, Type: taskSuccess, Condition: " good\n"}
	require.NoError(t, db.Insert(&padded).Run())
	assert.Equal(t, "good", padded.Condition)

	// Without a validator, a condition cannot be checked: it is refused.
	ConditionValidator = nil

	unchecked := Task{RuleID: rule.ID, Chain: ChainPre, Rank: 1, Type: taskSuccess, Condition: "good"}
	require.ErrorAs(t, db.Insert(&unchecked).Run(), &validation)

	plain := Task{RuleID: rule.ID, Chain: ChainPre, Rank: 1, Type: taskSuccess}
	require.NoError(t, db.Insert(&plain).Run(), "a task without a condition needs no validator")
}

func TestTaskAtKeepsWhatTheTaskDoes(t *testing.T) {
	t.Parallel()

	task := &Task{
		RuleID: 1, Chain: ChainPre, Rank: 3, Type: "COPY",
		Args: map[string]string{"path": "/out"}, Condition: `#RULE# == "a"`,
	}

	moved := task.At(2, ChainPost, 0)

	assert.Equal(t, &Task{
		RuleID: 2, Chain: ChainPost, Rank: 0, Type: "COPY",
		Args: map[string]string{"path": "/out"}, Condition: `#RULE# == "a"`,
	}, moved)
	assert.Equal(t, int8(3), task.Rank, "the task itself is left as it was")
}

func TestCheckConditionIsTheRuleOfTheTask(t *testing.T) {
	// Not parallel: the test sets the validator of the conditions.
	previous := ConditionValidator
	t.Cleanup(func() { ConditionValidator = previous })

	var read []string

	ConditionValidator = func(condition string) error {
		read = append(read, condition)
		if condition == "bad" {
			return errTestCondition
		}

		return nil
	}

	require.NoError(t, CheckCondition(""), "no condition")
	require.NoError(t, CheckCondition(" \t\n"), "emptying a condition is having none")
	require.NoError(t, CheckCondition(" good\n"))
	assert.Equal(t, []string{"good"}, read, "the condition is checked without the spaces around it")

	var validation *database.ValidationError

	err := CheckCondition("bad")
	require.ErrorAs(t, err, &validation, "the refusal of a task that holds it")
	assert.Contains(t, err.Error(), "unreadable condition")

	ConditionValidator = nil

	require.ErrorAs(t, CheckCondition("good"), &validation, "a condition that nothing can check is refused")
	require.NoError(t, CheckCondition(""))
}
