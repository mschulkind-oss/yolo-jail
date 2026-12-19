package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"strings"
)

const (
	notAcquiredMsg = "was not acquired by Runner"
	maxRunAttempt  = 3
)

type ghRun struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Conclusion string `json:"conclusion"`
	HeadSHA    string `json:"head_sha"`
	HeadBranch string `json:"head_branch"`
	RunNumber  int    `json:"run_number"`
	RunAttempt int    `json:"run_attempt"`
	WorkflowID int64  `json:"workflow_id"`
	Event      string `json:"event"`
}

type ghJob struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Conclusion string `json:"conclusion"`
	Steps      []any  `json:"steps"`
}

type ghAnnotation struct {
	Message string `json:"message"`
}

func isUnacquiredJob(job ghJob, anns []ghAnnotation) bool {
	if job.Conclusion != "failure" && job.Conclusion != "cancelled" {
		return false
	}
	if len(job.Steps) > 0 {
		return false
	}
	for _, a := range anns {
		if strings.Contains(a.Message, notAcquiredMsg) {
			return true
		}
	}
	return false
}

func supersededBy(run ghRun, newest *ghRun) *ghRun {
	if newest == nil || newest.ID == run.ID {
		return nil
	}
	if newest.HeadSHA != run.HeadSHA || newest.RunNumber > run.RunNumber {
		return newest
	}
	return nil
}

func decideRerun(run ghRun, jobs []ghJob, annsOf func(ghJob) ([]ghAnnotation, error), newest *ghRun) (bool, string, error) {
	if run.Conclusion != "failure" && run.Conclusion != "cancelled" {
		return false, fmt.Sprintf("the run concluded %s", run.Conclusion), nil
	}
	if newer := supersededBy(run, newest); newer != nil {
		sha := newer.HeadSHA
		if len(sha) > 12 {
			sha = sha[:12]
		}
		return false, fmt.Sprintf("not re-run: run %d (#%d, %s) is newer on %s, and a re-run would cancel it",
			newer.ID, newer.RunNumber, sha, run.HeadBranch), nil
	}
	attempt := run.RunAttempt
	if attempt == 0 {
		attempt = 1
	}
	if attempt >= maxRunAttempt {
		return false, fmt.Sprintf("attempt %d is the last this workflow re-runs", attempt), nil
	}
	var dropped, other []string
	for _, job := range jobs {
		switch job.Conclusion {
		case "success", "skipped", "neutral":
			continue
		}
		anns, err := annsOf(job)
		if err != nil {
			return false, "", err
		}
		if isUnacquiredJob(job, anns) {
			dropped = append(dropped, job.Name)
		} else {
			other = append(other, fmt.Sprintf("%s (%s)", job.Name, job.Conclusion))
		}
	}
	if len(other) > 0 {
		return false, "not re-run: a job that ran did not succeed: " + strings.Join(other, ", "), nil
	}
	if len(dropped) == 0 {
		return false, "no job was dropped for want of a runner", nil
	}
	return true, "re-running; no runner took: " + strings.Join(dropped, ", "), nil
}

func ghAPIJSON(args ...string) ([]byte, error) {
	cmd := exec.Command("gh", append([]string{"api"}, args...)...)
	return cmd.Output()
}

func runRerunUnacquired(_ []string, outw, errw io.Writer) int {
	repo := os.Getenv("REPO")
	runID := os.Getenv("RUN_ID")
	if repo == "" || runID == "" {
		fmt.Fprintln(errw, "rerun-unacquired: REPO and RUN_ID env vars are required")
		return 2
	}
	rawRun, err := ghAPIJSON(fmt.Sprintf("repos/%s/actions/runs/%s", repo, runID))
	if err != nil {
		fmt.Fprintf(errw, "rerun-unacquired: %v\n", err)
		return 1
	}
	var run ghRun
	if err := json.Unmarshal(rawRun, &run); err != nil {
		fmt.Fprintf(errw, "rerun-unacquired: parse run: %v\n", err)
		return 1
	}
	var jobs []ghJob
	for page := 1; ; page++ {
		rawJobs, err := ghAPIJSON(fmt.Sprintf("repos/%s/actions/runs/%s/attempts/%d/jobs?per_page=100&page=%d",
			repo, runID, run.RunAttempt, page))
		if err != nil {
			fmt.Fprintf(errw, "rerun-unacquired: %v\n", err)
			return 1
		}
		var resp struct {
			Jobs []ghJob `json:"jobs"`
		}
		if err := json.Unmarshal(rawJobs, &resp); err != nil {
			fmt.Fprintf(errw, "rerun-unacquired: parse jobs: %v\n", err)
			return 1
		}
		jobs = append(jobs, resp.Jobs...)
		if len(resp.Jobs) < 100 {
			break
		}
	}
	rawNewest, err := ghAPIJSON(fmt.Sprintf("repos/%s/actions/workflows/%d/runs?branch=%s&event=%s&per_page=1",
		repo, run.WorkflowID, url.QueryEscape(run.HeadBranch), run.Event))
	if err != nil {
		fmt.Fprintf(errw, "rerun-unacquired: %v\n", err)
		return 1
	}
	var newestResp struct {
		WorkflowRuns []ghRun `json:"workflow_runs"`
	}
	if err := json.Unmarshal(rawNewest, &newestResp); err != nil {
		fmt.Fprintf(errw, "rerun-unacquired: parse workflow_runs: %v\n", err)
		return 1
	}
	if len(newestResp.WorkflowRuns) == 0 {
		fmt.Fprintf(outw, "%s run %s: not re-run: the newest run of its branch could not be read\n", run.Name, runID)
		return 0
	}
	rerun, reason, err := decideRerun(run, jobs, func(job ghJob) ([]ghAnnotation, error) {
		rawAnns, err := ghAPIJSON(fmt.Sprintf("repos/%s/check-runs/%d/annotations", repo, job.ID))
		if err != nil {
			return nil, err
		}
		var anns []ghAnnotation
		if err := json.Unmarshal(rawAnns, &anns); err != nil {
			return nil, err
		}
		return anns, nil
	}, &newestResp.WorkflowRuns[0])
	if err != nil {
		fmt.Fprintf(errw, "rerun-unacquired: %v\n", err)
		return 1
	}
	fmt.Fprintf(outw, "%s run %s attempt %d: %s\n", run.Name, runID, run.RunAttempt, reason)
	if rerun {
		cmd := exec.Command("gh", "api", "-X", "POST", fmt.Sprintf("repos/%s/actions/runs/%s/rerun-failed-jobs", repo, runID))
		if err := cmd.Run(); err != nil {
			fmt.Fprintf(errw, "rerun-unacquired: rerun-failed-jobs: %v\n", err)
			return 1
		}
	}
	return 0
}
