package taskstate

import (
	"errors"
	"strings"
)

const MaxPlanSteps = 12

type PlanStep struct {
	Step   string `json:"step"`
	Status string `json:"status"`
}

func validatePlan(plan []PlanStep, explanation string) error {
	if len(plan) == 0 || len(plan) > MaxPlanSteps {
		return errors.New("plan must contain 1 through 12 steps")
	}
	if err := validateTextLimit("plan explanation", explanation, maxTaskSummaryBytes); err != nil {
		return err
	}
	active := false
	for _, step := range plan {
		if strings.TrimSpace(step.Step) == "" {
			return errors.New("plan step text is required")
		}
		if err := validateTextLimit("plan step", step.Step, 512); err != nil {
			return err
		}
		switch step.Status {
		case "pending", "completed":
		case "in_progress":
			if active {
				return errors.New("a plan can contain at most one in-progress step")
			}
			active = true
		default:
			return errors.New("invalid plan step status")
		}
	}
	return nil
}
