// Package tasks regroups all the different types of transfer tasks runners.
package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"code.waarp.fr/apps/gateway/gateway/pkg/database"
	"code.waarp.fr/apps/gateway/gateway/pkg/fs"
	"code.waarp.fr/apps/gateway/gateway/pkg/logging/log"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/types"
)

// Runner provides a way to execute tasks given a transfer context (rule, transfer).
type Runner struct {
	db       *database.DB
	Logger   *log.Logger
	transCtx *model.TransferContext
	Remote   any

	Ctx         context.Context
	Stop        context.CancelFunc
	lock        sync.WaitGroup
	fileDeleted bool
}

// NewTaskRunner returns a new tasks.Runner using the given elements.
func NewTaskRunner(db *database.DB, logger *log.Logger, transCtx *model.TransferContext) *Runner {
	ctx, cancel := context.WithCancel(context.Background())
	r := &Runner{
		db:       db,
		Logger:   logger,
		transCtx: transCtx,
		Ctx:      ctx,
	}

	r.Stop = func() {
		cancel()
		r.lock.Wait()
	}

	return r
}

// PreTasks executes the transfer's pre-tasks.
func (r *Runner) PreTasks(trace func(rank int) error) *Error {
	return r.runTasks(r.transCtx.PreTasks, trace)
}

// PostTasks executes the transfer's post-tasks.
func (r *Runner) PostTasks(trace func(rank int) error) *Error {
	return r.runTasks(r.transCtx.PostTasks, trace)
}

// ErrorTasks executes the transfer's error-tasks.
func (r *Runner) ErrorTasks(trace func(rank int)) *Error {
	return r.runTasks(r.transCtx.ErrTasks, func(rank int) error {
		if trace != nil {
			trace(rank)
		}

		return nil
	})
}

func (r *Runner) runTask(updTicker *time.Ticker, task *model.Task, taskInfo string) *Error {
	runner := model.GetTaskRunner(task.Type)
	if runner == nil {
		return newError(types.TeExternalOperation, "unknown task type: %s", task.Type)
	}

	// The condition of the task is evaluated first: false, the task is
	// skipped and the chain goes on; an error, the task fails. In the error
	// chain, the task is skipped instead: the error of the transfer stays the
	// one which is told, and the tasks which tell of it still run.
	met, condErr := evalCondition(task.Condition, r.transCtx)
	if condErr != nil && task.Chain == model.ChainError {
		r.Logger.Errorf("%s: condition %q: %v: the task is skipped", taskInfo, task.Condition, condErr)

		return r.updateProgress(updTicker, task)
	}

	if condErr != nil {
		r.Logger.Errorf("%s: condition %q: %v", taskInfo, task.Condition, condErr)
		r.transCtx.Transfer.ErrCode = types.TeExternalOperation
		r.transCtx.Transfer.ErrDetails = fmt.Sprintf("%s: condition %q: %v", taskInfo, task.Condition, condErr)

		return newErrorWith(types.TeExternalOperation, taskInfo+": condition", condErr)
	}

	if !met {
		r.Logger.Debugf("Skipping task %s: its condition %q is not met", taskInfo, task.Condition)

		return r.updateProgress(updTicker, task)
	}

	args, setupErr := r.setup(task)
	if setupErr != nil {
		r.Logger.Errorf("%s: setup failed: %v", taskInfo, setupErr)

		return newErrorWith(types.TeExternalOperation,
			fmt.Sprintf("%s: setup failed", taskInfo), setupErr)
	}

	r.Logger.Debugf("Executing task %s with args %s", taskInfo, mapToStr(args))

	runErr := func() (err error) {
		defer func() {
			if cause := recover(); cause != nil {
				err = newPanicError(cause)
			}
		}()

		if task.Chain == model.ChainError {
			return runner.Run(context.Background(), args, r.db, r.Logger, r.transCtx, r.Remote)
		}

		return runner.Run(r.Ctx, args, r.db, r.Logger, r.transCtx, r.Remote)
	}()

	if runErr != nil {
		warnErr, isWarn := errors.AsType[*WarningError](runErr)
		if !isWarn {
			r.Logger.Errorf("%s: %v", taskInfo, runErr)
			r.transCtx.Transfer.ErrCode = types.TeExternalOperation
			r.transCtx.Transfer.ErrDetails = fmt.Sprintf("%s: %v", taskInfo, runErr)

			return newErrorWith(types.TeExternalOperation, taskInfo, runErr)
		}

		r.Logger.Warningf("%s: %v", taskInfo, warnErr)
		r.transCtx.Transfer.ErrCode = types.TeWarning
		r.transCtx.Transfer.ErrDetails = fmt.Sprintf("%s: %v", taskInfo, warnErr)
	} else {
		r.Logger.Debug(taskInfo)
	}

	if task.Type == Delete {
		r.fileDeleted = true
	}

	return r.updateProgress(updTicker, task)
}

func (r *Runner) updateProgress(updTicker *time.Ticker, lastTask *model.Task) *Error {
	r.transCtx.Transfer.TaskNumber++

	size := r.getFilesize()
	if size >= 0 && size != r.transCtx.Transfer.Filesize {
		r.transCtx.Transfer.Filesize = size
	}

	select {
	case <-updTicker.C:
	default:
		return nil
	}

	if dbErr := r.db.Update(r.transCtx.Transfer).Cols("task_number", "error_code",
		"error_details", "filesize").Run(); dbErr != nil {
		r.Logger.Errorf("Failed to update transfer after task: %v", dbErr)

		if lastTask.Chain != model.ChainError {
			return newErrorWith(types.TeInternal, "failed to update transfer", dbErr)
		}
	}

	return nil
}

// runTasks executes sequentially the list of tasks given according to the
// Runner context.
func (r *Runner) runTasks(tasks []*model.Task, trace func(rank int) error) *Error {
	r.lock.Add(1)
	defer r.lock.Done()

	updTicker := time.NewTicker(time.Second)

	for i := int(r.transCtx.Transfer.TaskNumber); i < len(tasks); i++ {
		task := tasks[i]
		taskInfo := fmt.Sprintf("Task %s @ %s %s[%v]", task.Type, r.transCtx.Rule.Name,
			task.Chain, task.Rank)

		if task.Chain != model.ChainError {
			select {
			case <-r.Ctx.Done():
				return ErrTransferInterrupted
			default:
			}
		}

		if err := r.runTask(updTicker, task, taskInfo); err != nil {
			return err
		}

		if trace == nil {
			continue
		}

		if err := trace(i); err != nil {
			return newErrorWith(types.TeInternal, "task trace error", err)
		}
	}

	return nil
}

// setup contextualizes and unmarshalls the tasks arguments.
// It returns a json object exploitable by the task.
func (r *Runner) setup(t *model.Task) (map[string]string, error) {
	args, err := r.replace(t)
	if err != nil {
		return nil, err
	}

	return args, nil
}

// replaces all the context variables (#varname#) in the tasks arguments
// by their context value.
func (r *Runner) replace(t *model.Task) (map[string]string, error) {
	raw, jsonErr := json.Marshal(t.Args)
	if jsonErr != nil {
		return nil, fmt.Errorf("failed to serialize the task arguments: %w", jsonErr)
	}

	rawArgs, repErr := replaceVars(string(raw), r.transCtx)
	if repErr != nil {
		return nil, repErr
	}

	var newArgs map[string]string
	if err := json.Unmarshal([]byte(rawArgs), &newArgs); err != nil {
		return nil, fmt.Errorf("failed to deserialize the task arguments: %w", err)
	}

	return newArgs, nil
}

func (r *Runner) getFilesize() int64 {
	if !r.transCtx.Rule.IsSend || r.fileDeleted {
		return -1
	}

	info, err := fs.Stat(r.transCtx.Transfer.LocalPath)
	if err != nil {
		r.Logger.Warningf("Failed to retrieve file size: %v", err)

		return -1
	}

	return info.Size()
}
