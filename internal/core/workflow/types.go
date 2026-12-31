package workflow

import (
	"context"

	"github.com/paper-format-checker/backend/internal/core/verify"
)

type Status string

const (
	StatusUploaded      Status = "uploaded"
	StatusRunning       Status = "running"
	StatusPatched       Status = "patched"
	StatusVerifiedPass  Status = "verified_pass"
	StatusManualReview  Status = "manual_review"
	StatusFailed        Status = "failed"
	StageRunning        string = "running"
	StageVerified       string = "verified"
	StageManualReview   string = "manual_review"
	StagePatchAttempted string = "patch_attempted"
	StageFailed         string = "failed"
)

type RunInput struct {
	OutputPath string
}

type RunResult struct {
	Status         Status
	VerifyResult   verify.Result
	Attempts       int
	PatchSummary   []string
	RolledBack     bool
	RollbackReason string
}

type PatchWriter interface {
	Apply(context.Context, string) error
}

type StagedPatchWriter interface {
	ApplyStages(context.Context, string) ([]string, error)
}

type IssueAwarePatchWriter interface {
	ApplyForIssues(context.Context, string, []verify.Issue) ([]string, error)
}

type Verifier interface {
	Verify(context.Context, string) (verify.Result, error)
}
