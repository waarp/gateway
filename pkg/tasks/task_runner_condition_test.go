package tasks

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"code.waarp.fr/apps/gateway/gateway/pkg/database/dbtest"
	"code.waarp.fr/apps/gateway/gateway/pkg/logging/logtest"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/types"
)

// conditionRunner is a task runner on a transfer of the file "report.csv".
func conditionRunner(tb testing.TB) *Runner {
	tb.Helper()

	db := dbtest.TestDatabase(tb)

	rule := &model.Rule{Name: "rule", IsSend: true, Path: "path"}
	require.NoError(tb, db.Insert(rule).Run())

	client := &model.Client{Name: "cli", Protocol: testProtocol}
	require.NoError(tb, db.Insert(client).Run())

	agent := &model.RemoteAgent{Name: "agent", Protocol: client.Protocol, Address: types.Addr("localhost", 6622)}
	require.NoError(tb, db.Insert(agent).Run())

	account := &model.RemoteAccount{RemoteAgentID: agent.ID, Login: "toto"}
	require.NoError(tb, db.Insert(account).Run())

	trans := &model.Transfer{
		RuleID:          rule.ID,
		ClientID:        client.NullableID(),
		RemoteAccountID: account.NullableID(),
		SrcFilename:     "/src/report.csv",
		DestFilename:    "/dst/report.csv",
		LocalPath:       filepath.Join(tb.TempDir(), "report.csv"),
		TransferInfo:    map[string]any{"size": "abc"},
	}
	require.NoError(tb, db.Insert(trans).Run())

	return &Runner{
		db:       db,
		Logger:   logtest.GetTestLogger(tb),
		transCtx: &model.TransferContext{Rule: rule, Transfer: trans},
		Ctx:      tb.Context(),
	}
}

// chainOf makes a chain of test tasks, one per condition.
func chainOf(chain model.Chain, types []string, conditions ...string) []*model.Task {
	tasks := make([]*model.Task, len(conditions))
	for i, condition := range conditions {
		tasks[i] = &model.Task{
			Chain: chain, Rank: int8(i), Type: types[i], Args: map[string]string{}, Condition: condition,
		}
	}

	return tasks
}

// ran reads what the test tasks wrote, in order.
func ran(tb testing.TB) []string {
	tb.Helper()

	close(dummyTaskCheck)

	var done []string
	for name := range dummyTaskCheck {
		done = append(done, name)
	}

	return done
}

// The tests share the channel the test tasks write to: they do not run in
// parallel.
func TestRunnerSkipsATaskWhoseConditionIsNotMet(t *testing.T) {
	proc := conditionRunner(t)
	dummyTaskCheck = make(chan string, 3)

	tasks := chainOf(model.ChainPre, []string{taskSuccess, taskSuccess, taskWarning},
		`glob(#TRUEFILENAME#, "*.csv")`, `glob(#TRUEFILENAME#, "*.txt")`, "")

	var traced []int

	require.Nil(t, proc.runTasks(tasks, func(rank int) error {
		traced = append(traced, rank)

		return nil
	}))

	assert.Equal(t, []string{"SUCCESS", "WARNING"}, ran(t),
		"the first task runs, the second is skipped, the chain goes on")
	assert.Equal(t, int8(3), proc.transCtx.Transfer.TaskNumber,
		"a skipped task counts in the progress as a task done")
	assert.Equal(t, []int{0, 1, 2}, traced)
}

func TestRunnerFailsTheChainWhenAConditionCannotBeEvaluated(t *testing.T) {
	proc := conditionRunner(t)
	dummyTaskCheck = make(chan string, 3)

	tasks := chainOf(model.ChainPre, []string{taskSuccess, taskSuccess, taskSuccess},
		"", `#TI_size# > 100`, "")

	err := proc.runTasks(tasks, nil)
	require.NotNil(t, err)

	assert.Equal(t, []string{"SUCCESS"}, ran(t), "neither the task nor the ones after it run")
	assert.Equal(t, types.TeExternalOperation, proc.transCtx.Transfer.ErrCode)
	assert.Equal(t, "Task TESTSUCCESS @ rule PRE[1]: condition \"#TI_size# > 100\": "+
		"failed to evaluate the condition: invalid operation: string > int",
		proc.transCtx.Transfer.ErrDetails, "the error gives the condition as it was written")
	assert.Equal(t, int8(1), proc.transCtx.Transfer.TaskNumber)
}

func TestRunnerNeverRunsATaskWhoseConditionIsNotValid(t *testing.T) {
	proc := conditionRunner(t)
	dummyTaskCheck = make(chan string, 2)

	// A condition that reached the database without being checked.
	tasks := chainOf(model.ChainPost, []string{taskSuccess}, `not ("#RULE#" == "other")`)

	require.NotNil(t, proc.runTasks(tasks, nil))
	assert.Empty(t, ran(t))
}

func TestRunnerGoesOnWithTheErrorChainWhenAConditionCannotBeEvaluated(t *testing.T) {
	proc := conditionRunner(t)
	dummyTaskCheck = make(chan string, 3)

	var logs bytes.Buffer

	proc.Logger = logtest.GetTestLogger(t, logtest.WithWriter(&logs))

	// The transfer failed: the error tasks tell of its error.
	proc.transCtx.Transfer.ErrCode = types.TeDataTransfer
	proc.transCtx.Transfer.ErrDetails = "connection lost"

	tasks := chainOf(model.ChainError, []string{taskSuccess, taskSuccess, taskSuccess},
		"", `#TI_size# > 100`, "")

	require.Nil(t, proc.runTasks(tasks, nil), "the error chain does not stop on a condition")

	assert.Equal(t, []string{"SUCCESS", "SUCCESS"}, ran(t),
		"the task whose condition cannot be evaluated is skipped, the ones after it run")
	assert.Equal(t, types.TeDataTransfer, proc.transCtx.Transfer.ErrCode, "the error of the transfer stays")
	assert.Equal(t, "connection lost", proc.transCtx.Transfer.ErrDetails)
	assert.Contains(t, logs.String(), "ERROR")
	assert.Contains(t, logs.String(), `condition "#TI_size# > 100": failed to evaluate the condition`)
	assert.Contains(t, logs.String(), "the task is skipped")
}
