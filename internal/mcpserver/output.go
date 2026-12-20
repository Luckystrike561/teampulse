package mcpserver

import (
	"math"
	"time"

	"github.com/Luckystrike561/teampulse/internal/collector"
	"github.com/Luckystrike561/teampulse/internal/insight"
	"github.com/Luckystrike561/teampulse/internal/model"
)

type windowOutput struct {
	Since time.Time `json:"since"`
	Until time.Time `json:"until"`
	Repo  string    `json:"repo,omitempty" jsonschema:"absent for every repository"`
	Days  int       `json:"days"`
}

type pullRequestOutput struct {
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
	MergedAt         time.Time `json:"merged_at,omitzero"`
	ClosedAt         time.Time `json:"closed_at,omitzero"`
	Repo             string    `json:"repo"`
	Title            string    `json:"title"`
	URL              string    `json:"url"`
	Author           string    `json:"author"`
	State            string    `json:"state" jsonschema:"open, merged or closed"`
	Checks           string    `json:"checks" jsonschema:"head commit CI: pending, success or failure"`
	PendingReviewers []string  `json:"pending_reviewers,omitempty"`
	Number           int       `json:"number"`
	SizeLines        int       `json:"size_lines" jsonschema:"added plus deleted lines"`
	IsDraft          bool      `json:"is_draft"`
}

type blockerOutput struct {
	Since     time.Time `json:"since"`
	Reason    string    `json:"reason" jsonschema:"what the pull request waits for"`
	WaitingOn []string  `json:"waiting_on" jsonschema:"logins who can unblock it"`
	AgeHours  float64   `json:"age_hours"`
}

type blockedPullRequestOutput struct {
	PullRequest pullRequestOutput `json:"pull_request"`
	Blocker     blockerOutput     `json:"blocker"`
}

type phasesOutput struct {
	DraftHours           float64 `json:"draft_hours"`
	FirstReviewWaitHours float64 `json:"first_review_wait_hours" jsonschema:"still running unless has_first_review"`
	AuthorResponseHours  float64 `json:"author_response_hours" jsonschema:"time spent answering change requests"`
	MergeWaitHours       float64 `json:"merge_wait_hours" jsonschema:"from the last approval to the merge"`
	CycleHours           float64 `json:"cycle_hours" jsonschema:"from creation to merge, or to now while open"`
	ReviewRounds         int     `json:"review_rounds" jsonschema:"reviews that requested changes"`
	HasFirstReview       bool    `json:"has_first_review"`
}

type authoredPullRequestOutput struct {
	Blocker     *blockerOutput    `json:"blocker,omitempty" jsonschema:"what it waits for, only while open"`
	PullRequest pullRequestOutput `json:"pull_request"`
	Phases      phasesOutput      `json:"phases"`
}

type personStatsOutput struct {
	LastActivity                time.Time `json:"last_activity,omitzero"`
	MedianCycleHours            *float64  `json:"median_cycle_hours,omitempty" jsonschema:"opening to merge"`
	P90CycleHours               *float64  `json:"p90_cycle_hours,omitempty" jsonschema:"slowest 10% of merges"`
	MedianFirstReviewWaitHours  *float64  `json:"median_first_review_wait_hours,omitempty" jsonschema:"wait on their PRs"`
	MedianAuthorResponseHours   *float64  `json:"median_author_response_hours,omitempty" jsonschema:"answering changes"`
	MedianReviewResponseHours   *float64  `json:"median_review_response_hours,omitempty" jsonschema:"asked to reviewed"`
	Login                       string    `json:"login"`
	PendingReviewWaitHours      float64   `json:"pending_review_wait_hours" jsonschema:"summed over open requests"`
	Opened                      int       `json:"opened"`
	Merged                      int       `json:"merged"`
	MergedWithoutChangesPercent int       `json:"merged_without_changes_percent" jsonschema:"no rework asked"`
	Abandoned                   int       `json:"abandoned" jsonschema:"closed without merge"`
	MedianSizeLines             int       `json:"median_size_lines"`
	LargePercent                int       `json:"large_percent" jsonschema:"opened over 400 lines"`
	DraftPercent                int       `json:"draft_percent"`
	ReviewRounds                int       `json:"review_rounds" jsonschema:"change requests received"`
	Reviews                     int       `json:"reviews" jsonschema:"reviews submitted"`
	Approvals                   int       `json:"approvals" jsonschema:"on others' PRs"`
	SilentApprovals             int       `json:"silent_approvals" jsonschema:"approved, never commented"`
	ChangesRequested            int       `json:"changes_requested" jsonschema:"on others' PRs"`
	ReviewsReceived             int       `json:"reviews_received" jsonschema:"by others on theirs"`
	ReviewComments              int       `json:"review_comments"`
	Comments                    int       `json:"comments"`
	Commits                     int       `json:"commits"`
	ActiveDays                  int       `json:"active_days"`
	Repos                       int       `json:"repos" jsonschema:"repositories active in"`
	OpenPullRequests            int       `json:"open_pull_requests" jsonschema:"their pull requests open now"`
	PendingReviews              int       `json:"pending_reviews" jsonschema:"open pull requests awaiting their review"`
}

type previousStatsOutput struct {
	MedianCycleHours            *float64 `json:"median_cycle_hours,omitempty"`
	MedianAuthorResponseHours   *float64 `json:"median_author_response_hours,omitempty"`
	MedianReviewResponseHours   *float64 `json:"median_review_response_hours,omitempty"`
	Opened                      int      `json:"opened"`
	Merged                      int      `json:"merged"`
	MergedWithoutChangesPercent int      `json:"merged_without_changes_percent"`
	Reviews                     int      `json:"reviews"`
	ReviewComments              int      `json:"review_comments"`
	Commits                     int      `json:"commits"`
	ActiveDays                  int      `json:"active_days"`
}

type mediansOutput struct {
	CycleHours                  *float64 `json:"cycle_hours,omitempty"`
	P90CycleHours               *float64 `json:"p90_cycle_hours,omitempty"`
	FirstReviewWaitHours        *float64 `json:"first_review_wait_hours,omitempty"`
	AuthorResponseHours         *float64 `json:"author_response_hours,omitempty"`
	ReviewResponseHours         *float64 `json:"review_response_hours,omitempty"`
	SizeLines                   int      `json:"size_lines"`
	LargePercent                int      `json:"large_percent"`
	DraftPercent                int      `json:"draft_percent"`
	MergedWithoutChangesPercent int      `json:"merged_without_changes_percent"`
	Reviews                     int      `json:"reviews"`
	ReviewsReceived             int      `json:"reviews_received"`
	ActiveDays                  int      `json:"active_days"`
}

type reviewPairOutput struct {
	Reviewer string `json:"reviewer"`
	Author   string `json:"author"`
	Reviews  int    `json:"reviews"`
}

type reviewCountOutput struct {
	Login   string `json:"login"`
	Reviews int    `json:"reviews"`
}

type checkInOutput struct {
	LastActivity     time.Time                  `json:"last_activity,omitzero" jsonschema:"absent when never seen"`
	Login            string                     `json:"login"`
	OpenPullRequests []blockedPullRequestOutput `json:"open_pull_requests" jsonschema:"with what each waits for"`
	QuietWorkingDays int                        `json:"quiet_working_days"`
	PendingReviews   int                        `json:"pending_reviews"`
}

type contributionOutput struct {
	Login   string `json:"login"`
	Actions int    `json:"actions" jsonschema:"pull requests opened, reviews, comments and commits"`
}

type repoStatsOutput struct {
	LastActivity     time.Time            `json:"last_activity,omitzero"`
	MedianCycleHours *float64             `json:"median_cycle_hours,omitempty"`
	Repo             string               `json:"repo"`
	Contributors     []contributionOutput `json:"contributors" jsonschema:"most actions first, bots left out"`
	Open             int                  `json:"open"`
	Merged           int                  `json:"merged"`
	Stuck            int                  `json:"stuck" jsonschema:"stuck pull requests, review not requested left out"`
	BusFactor        int                  `json:"bus_factor" jsonschema:"fewest people doing half the work"`
}

type blockerCountOutput struct {
	Reason       string `json:"reason" jsonschema:"what the pull requests wait for"`
	PullRequests int    `json:"pull_requests"`
}

type ageBucketOutput struct {
	MaxHours     *float64 `json:"max_hours,omitempty" jsonschema:"absent on the oldest bucket"`
	MinHours     float64  `json:"min_hours"`
	PullRequests int      `json:"pull_requests" jsonschema:"open pull requests opened this long ago"`
}

type bucketOutput struct {
	Start            time.Time `json:"start"`
	MedianCycleHours *float64  `json:"median_cycle_hours,omitempty" jsonschema:"over pull requests merged in it"`
	Opened           int       `json:"opened"`
	Merged           int       `json:"merged"`
	Closed           int       `json:"closed" jsonschema:"closed without merge"`
	Reviews          int       `json:"reviews" jsonschema:"on someone else's pull request"`
	Actions          int       `json:"actions" jsonschema:"pull requests opened and every timeline event"`
}

type syncStatusOutput struct {
	FinishedAt         time.Time `json:"finished_at,omitzero" jsonschema:"absent before the first sync"`
	PausedUntil        time.Time `json:"paused_until,omitzero" jsonschema:"when a sync stopped by the rate limit resumes"`
	Error              string    `json:"error,omitempty" jsonschema:"why the latest sync failed"`
	SyncedPullRequests int       `json:"synced_pull_requests" jsonschema:"pull requests stored by the latest sync"`
	IsRunning          bool      `json:"is_running"`
}

func hours(d time.Duration) float64 {
	return math.Round(d.Hours()*10) / 10
}

func medianHours(median insight.Median) *float64 {
	if !median.IsKnown {
		return nil
	}

	value := hours(median.Value)

	return &value
}

func pullRequestToOutput(pr *model.PullRequest) pullRequestOutput {
	return pullRequestOutput{
		CreatedAt:        pr.CreatedAt,
		UpdatedAt:        pr.UpdatedAt,
		MergedAt:         pr.MergedAt,
		ClosedAt:         pr.ClosedAt,
		Repo:             pr.Repo,
		Title:            pr.Title,
		URL:              pr.URL,
		Author:           pr.Author,
		State:            pr.State.String(),
		Checks:           pr.Checks.String(),
		PendingReviewers: pr.PendingReviewers,
		Number:           pr.Number,
		SizeLines:        pr.Size(),
		IsDraft:          pr.IsDraft,
	}
}

func blockerToOutput(blocker insight.Blocker, now time.Time) blockerOutput {
	return blockerOutput{
		Since:     blocker.Since,
		Reason:    blocker.Kind.String(),
		WaitingOn: blocker.Waiting,
		AgeHours:  hours(now.Sub(blocker.Since)),
	}
}

func blockedPullRequestsToOutput(stuck []insight.StuckPullRequest, now time.Time) []blockedPullRequestOutput {
	outputs := make([]blockedPullRequestOutput, 0, len(stuck))
	for _, pr := range stuck {
		outputs = append(outputs, blockedPullRequestOutput{
			PullRequest: pullRequestToOutput(pr.PullRequest),
			Blocker:     blockerToOutput(pr.Blocker, now),
		})
	}

	return outputs
}

func authoredToOutput(authored []insight.AuthoredPullRequest, now time.Time) []authoredPullRequestOutput {
	outputs := make([]authoredPullRequestOutput, 0, len(authored))
	for _, row := range authored {
		output := authoredPullRequestOutput{
			PullRequest: pullRequestToOutput(row.PullRequest),
			Phases: phasesOutput{
				DraftHours:           hours(row.Phases.Draft),
				FirstReviewWaitHours: hours(row.Phases.FirstReviewWait),
				AuthorResponseHours:  hours(row.Phases.AuthorResponse),
				MergeWaitHours:       hours(row.Phases.MergeWait),
				CycleHours:           hours(row.Phases.Cycle),
				ReviewRounds:         row.Phases.ReviewRounds,
				HasFirstReview:       row.Phases.HasFirstReview,
			},
		}
		if row.PullRequest.IsOpen() {
			blocker := blockerToOutput(row.Blocker, now)
			output.Blocker = &blocker
		}

		outputs = append(outputs, output)
	}

	return outputs
}

func personStatsToOutput(stats insight.PersonStats) personStatsOutput {
	return personStatsOutput{
		LastActivity:                stats.LastActivity,
		MedianCycleHours:            medianHours(stats.MedianCycle),
		P90CycleHours:               medianHours(stats.P90Cycle),
		MedianFirstReviewWaitHours:  medianHours(stats.MedianFirstReviewWait),
		MedianAuthorResponseHours:   medianHours(stats.MedianAuthorResponse),
		MedianReviewResponseHours:   medianHours(stats.MedianReviewResponse),
		Login:                       stats.Login,
		PendingReviewWaitHours:      hours(stats.PendingReviewWait),
		Opened:                      stats.Opened,
		Merged:                      stats.Merged,
		MergedWithoutChangesPercent: stats.MergedWithoutChangesPercent,
		Abandoned:                   stats.Abandoned,
		MedianSizeLines:             stats.MedianSize,
		LargePercent:                stats.LargePercent,
		DraftPercent:                stats.DraftPercent,
		ReviewRounds:                stats.ReviewRounds,
		Reviews:                     stats.Reviews,
		Approvals:                   stats.Approvals,
		SilentApprovals:             stats.SilentApprovals,
		ChangesRequested:            stats.ChangesRequested,
		ReviewsReceived:             stats.ReviewsReceived,
		ReviewComments:              stats.ReviewComments,
		Comments:                    stats.Comments,
		Commits:                     stats.Commits,
		ActiveDays:                  stats.ActiveDays,
		Repos:                       stats.Repos,
		OpenPullRequests:            stats.OpenPRs,
		PendingReviews:              stats.PendingReviews,
	}
}

func previousStatsToOutput(stats insight.PersonStats) previousStatsOutput {
	return previousStatsOutput{
		MedianCycleHours:            medianHours(stats.MedianCycle),
		MedianAuthorResponseHours:   medianHours(stats.MedianAuthorResponse),
		MedianReviewResponseHours:   medianHours(stats.MedianReviewResponse),
		Opened:                      stats.Opened,
		Merged:                      stats.Merged,
		MergedWithoutChangesPercent: stats.MergedWithoutChangesPercent,
		Reviews:                     stats.Reviews,
		ReviewComments:              stats.ReviewComments,
		Commits:                     stats.Commits,
		ActiveDays:                  stats.ActiveDays,
	}
}

func mediansToOutput(medians insight.Medians) mediansOutput {
	return mediansOutput{
		CycleHours:                  medianHours(medians.Cycle),
		P90CycleHours:               medianHours(medians.P90Cycle),
		FirstReviewWaitHours:        medianHours(medians.FirstReviewWait),
		AuthorResponseHours:         medianHours(medians.AuthorResponse),
		ReviewResponseHours:         medianHours(medians.ReviewResponse),
		SizeLines:                   medians.Size,
		LargePercent:                medians.LargePercent,
		DraftPercent:                medians.DraftPercent,
		MergedWithoutChangesPercent: medians.MergedWithoutChangesPercent,
		Reviews:                     medians.Reviews,
		ReviewsReceived:             medians.ReviewsReceived,
		ActiveDays:                  medians.ActiveDays,
	}
}

func reviewPairsToOutput(pairs []insight.ReviewPair) []reviewPairOutput {
	outputs := make([]reviewPairOutput, 0, len(pairs))
	for _, pair := range pairs {
		outputs = append(outputs, reviewPairOutput{Reviewer: pair.Reviewer, Author: pair.Author, Reviews: pair.Reviews})
	}

	return outputs
}

func reviewCountsToOutput(counts []insight.ReviewCount) []reviewCountOutput {
	outputs := make([]reviewCountOutput, 0, len(counts))
	for _, count := range counts {
		outputs = append(outputs, reviewCountOutput{Login: count.Login, Reviews: count.Reviews})
	}

	return outputs
}

func checkInsToOutput(checkIns []insight.CheckIn, now time.Time) []checkInOutput {
	outputs := make([]checkInOutput, 0, len(checkIns))
	for _, checkIn := range checkIns {
		outputs = append(outputs, checkInOutput{
			LastActivity:     checkIn.LastActivity,
			Login:            checkIn.Login,
			OpenPullRequests: blockedPullRequestsToOutput(checkIn.Blocked, now),
			QuietWorkingDays: checkIn.QuietWorkingDays,
			PendingReviews:   checkIn.PendingReviews,
		})
	}

	return outputs
}

func repoStatsToOutput(stats []insight.RepoStats) []repoStatsOutput {
	outputs := make([]repoStatsOutput, 0, len(stats))
	for _, repo := range stats {
		contributors := make([]contributionOutput, 0, len(repo.Contributors))
		for _, contribution := range repo.Contributors {
			contributors = append(contributors, contributionOutput{Login: contribution.Login, Actions: contribution.Actions})
		}

		outputs = append(outputs, repoStatsOutput{
			LastActivity:     repo.LastActivity,
			MedianCycleHours: medianHours(repo.MedianCycle),
			Repo:             repo.Repo,
			Contributors:     contributors,
			Open:             repo.Open,
			Merged:           repo.Merged,
			Stuck:            repo.Stuck,
			BusFactor:        repo.BusFactor,
		})
	}

	return outputs
}

func syncStatusToOutput(status collector.Status) syncStatusOutput {
	output := syncStatusOutput{
		FinishedAt:         status.FinishedAt,
		PausedUntil:        status.PausedUntil,
		SyncedPullRequests: status.Synced,
		IsRunning:          status.IsRunning,
	}
	if status.Err != nil {
		output.Error = status.Err.Error()
	}

	return output
}

func blockerCountsToOutput(counts []insight.BlockerCount) []blockerCountOutput {
	outputs := make([]blockerCountOutput, 0, len(counts))
	for _, count := range counts {
		outputs = append(outputs, blockerCountOutput{Reason: count.Kind.String(), PullRequests: count.PullRequests})
	}

	return outputs
}

func ageBucketsToOutput(ages []insight.AgeBucket) []ageBucketOutput {
	outputs := make([]ageBucketOutput, 0, len(ages))
	for _, age := range ages {
		output := ageBucketOutput{MinHours: hours(age.Min), PullRequests: age.PullRequests}
		if age.Max > 0 {
			maxHours := hours(age.Max)
			output.MaxHours = &maxHours
		}

		outputs = append(outputs, output)
	}

	return outputs
}

func bucketsToOutput(buckets []insight.Bucket) []bucketOutput {
	outputs := make([]bucketOutput, 0, len(buckets))
	for _, bucket := range buckets {
		outputs = append(outputs, bucketOutput{
			Start:            bucket.Start,
			MedianCycleHours: medianHours(bucket.MedianCycle),
			Opened:           bucket.Opened,
			Merged:           bucket.Merged,
			Closed:           bucket.Closed,
			Reviews:          bucket.Reviews,
			Actions:          bucket.Actions,
		})
	}

	return outputs
}

func heatmapToOutput(heatmap insight.Heatmap) [][]int {
	days := make([][]int, 0, len(heatmap))
	for _, day := range heatmap {
		days = append(days, day[:])
	}

	return days
}
