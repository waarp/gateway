package migrations

import "fmt"

// ver0_19_0AddTaskRunConditionUp adds the condition a task runs under. The
// column is not named "condition": the word is reserved by MySQL.
func ver0_19_0AddTaskRunConditionUp(db Actions) error {
	if err := db.AlterTable("tasks",
		AddColumn{Name: "run_condition", Type: Text{}, NotNull: true, Default: ""},
	); err != nil {
		return fmt.Errorf(`failed to add the "run_condition" column to "tasks": %w`, err)
	}

	return nil
}

func ver0_19_0AddTaskRunConditionDown(db Actions) error {
	if err := db.AlterTable("tasks",
		DropColumn{Name: "run_condition"},
	); err != nil {
		return fmt.Errorf(`failed to drop the "run_condition" column from "tasks": %w`, err)
	}

	return nil
}
