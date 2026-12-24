package migrations

import (
	"errors"
	"fmt"
	"math"
	"strconv"
)

// The forms of the web interface of 0.18.0 let a growth factor of the retries
// that is not a finite number reach a client ("inf", and "nan" on PostgreSQL),
// which hands it down to its transfers, and a TRANSFER task keep a factor
// beyond 32 bits. The JSON of the REST API and of the export cannot write
// them. The migration brings them back to a finite number that keeps the
// schedule: the wait was capped at the largest 32-bit value either way. A NaN,
// which gave no wait at all, becomes 1: a constant wait.

func ver0_18_1RepairRetryFactorsUp(db Actions) error {
	for _, table := range []string{"clients", "transfers"} {
		if err := _ver0_18_1RepairFactorsOf(db, table); err != nil {
			return err
		}
	}

	return _ver0_18_1RepairTransferTasks(db)
}

// _ver0_18_1FiniteFactor is the factor to store in place of one that is not a
// finite number in 32 bits, and false; the factor itself, and true, otherwise.
func _ver0_18_1FiniteFactor(factor float64) (float64, bool) {
	stored := float64(float32(factor))

	switch {
	case math.IsNaN(stored):
		return 1, false
	case math.IsInf(stored, 1):
		return math.MaxFloat32, false
	case math.IsInf(stored, -1):
		return -math.MaxFloat32, false
	default:
		return factor, true
	}
}

type _ver0_18_1Repair struct {
	id     int64
	factor float64
}

// _ver0_18_1FactorsToRepair are the rows of the table whose factor is not a
// finite number, with the factor to store. The table is one of the two the
// migration names.
func _ver0_18_1FactorsToRepair(db Actions, table string) ([]_ver0_18_1Repair, error) {
	//nolint:gosec // the table is one of the migration's own names
	rows, queryErr := db.Query("SELECT id, retry_increment_factor FROM " + table)
	if queryErr != nil {
		return nil, fmt.Errorf("failed to retrieve the retry factors of the %s: %w", table, queryErr)
	}

	defer rows.Close()

	var repairs []_ver0_18_1Repair

	for rows.Next() {
		var (
			id     int64
			factor float64
		)

		if err := rows.Scan(&id, &factor); err != nil {
			return nil, fmt.Errorf("failed to scan a retry factor of the %s: %w", table, err)
		}

		if finite, ok := _ver0_18_1FiniteFactor(factor); !ok {
			repairs = append(repairs, _ver0_18_1Repair{id: id, factor: finite})
		}
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to retrieve the retry factors of the %s: %w", table, err)
	}

	return repairs, nil
}

func _ver0_18_1RepairFactorsOf(db Actions, table string) error {
	repairs, err := _ver0_18_1FactorsToRepair(db, table)
	if err != nil {
		return err
	}

	for _, repair := range repairs {
		//nolint:gosec // the table is one of the migration's own names
		if execErr := db.Exec("UPDATE "+table+" SET retry_increment_factor=? WHERE id=?",
			repair.factor, repair.id); execErr != nil {
			return fmt.Errorf("failed to repair the retry factor of the %s %d: %w", table, repair.id, execErr)
		}
	}

	return nil
}

type _ver0_18_1Task struct {
	ruleID int64
	chain  string
	rank   int64
	args   jsonObj
}

func _ver0_18_1TransferTasks(db Actions) ([]*_ver0_18_1Task, error) {
	rows, queryErr := db.Query("SELECT rule_id, chain, rank, args FROM tasks WHERE type='TRANSFER'")
	if queryErr != nil {
		return nil, fmt.Errorf("failed to retrieve the TRANSFER tasks: %w", queryErr)
	}

	defer rows.Close()

	var tasks []*_ver0_18_1Task

	for rows.Next() {
		var task _ver0_18_1Task

		if err := rows.Scan(&task.ruleID, &task.chain, &task.rank, &task.args); err != nil {
			return nil, fmt.Errorf("failed to scan a TRANSFER task: %w", err)
		}

		tasks = append(tasks, &task)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to retrieve the TRANSFER tasks: %w", err)
	}

	return tasks, nil
}

// _ver0_18_1RepairTransferTasks rewrites the "retryIncrementFactor" argument
// of the TRANSFER tasks that is a number, but not a finite one in 32 bits. A
// value that is not a number is left as it is: the task refuses it already.
func _ver0_18_1RepairTransferTasks(db Actions) error {
	tasks, err := _ver0_18_1TransferTasks(db)
	if err != nil {
		return err
	}

	for _, task := range tasks {
		raw, isText := task.args["retryIncrementFactor"].(string)
		if !isText {
			continue
		}

		factor, parseErr := strconv.ParseFloat(raw, 64)
		if parseErr != nil && !errors.Is(parseErr, strconv.ErrRange) {
			continue
		}

		finite, ok := _ver0_18_1FiniteFactor(factor)
		if ok {
			continue
		}

		task.args["retryIncrementFactor"] = strconv.FormatFloat(finite, 'g', -1, 64)

		if execErr := db.Exec("UPDATE tasks SET args=? WHERE rule_id=? AND chain=? AND rank=?",
			&task.args, task.ruleID, task.chain, task.rank); execErr != nil {
			return fmt.Errorf("failed to repair the retry factor of a TRANSFER task of the rule %d: %w",
				task.ruleID, execErr)
		}
	}

	return nil
}
