package postgres_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"lifeos/internal/auth"
	"lifeos/internal/httpapi"
	"lifeos/internal/life"
	"lifeos/internal/postgres"
	"lifeos/migrations"
)

func TestCoreQuestWorkflow(t *testing.T) {
	db, repository, service, authService, accountID := integrationDatabase(t)
	ctx := life.WithAccountID(context.Background(), accountID)

	player, err := repository.PlayerForUser(ctx, accountID)
	if err != nil {
		t.Fatal(err)
	}
	location, err := time.LoadLocation(player.Timezone)
	if err != nil {
		t.Fatal(err)
	}
	today := time.Now().In(location)
	todayISOWeekday := int(today.Weekday())
	if todayISOWeekday == 0 {
		todayISOWeekday = 7
	}

	habit, err := service.CreateHabit(ctx, life.HabitInput{
		Name:         "Integration Loop",
		Difficulty:   "Medium",
		CompletionXP: 13,
		MissPenalty:  4,
		ActiveDays:   []int{1, 2, 3, 4, 5, 6, 7},
	})
	if err != nil {
		t.Fatal(err)
	}

	quests, err := service.Quests(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	quest, exists := questForHabit(quests, habit.ID)
	if !exists {
		t.Fatal("daily habit did not receive today's quest")
	}
	again, err := service.Quests(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := questForHabit(again, habit.ID); !exists {
		t.Fatal("idempotent generation removed an existing quest")
	}
	var questCount int
	if err := db.QueryRowContext(ctx, `
		SELECT count(*) FROM daily_quests WHERE habit_id = $1 AND quest_date = $2
	`, habit.ID, today.Format(time.DateOnly)).Scan(&questCount); err != nil {
		t.Fatal(err)
	}
	if questCount != 1 {
		t.Fatalf("quest count after repeated generation = %d, want 1", questCount)
	}

	summary, err := service.Summary(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if summary.PendingPenaltyXP < int64(habit.MissPenalty) || summary.AppliedPenaltyXP != 0 {
		t.Fatalf("open-day penalty summary = pending %d / applied %d",
			summary.PendingPenaltyXP, summary.AppliedPenaltyXP)
	}
	if summary.MissedQuests != 0 {
		t.Fatalf("open day reports %d missed quests, want 0", summary.MissedQuests)
	}
	initialPendingPenalty := summary.PendingPenaltyXP

	const concurrentCompletions = 8
	completionErrors := make(chan error, concurrentCompletions)
	for range concurrentCompletions {
		go func() {
			_, err := service.CompleteQuest(ctx, quest.ID)
			completionErrors <- err
		}()
	}
	for range concurrentCompletions {
		if err := <-completionErrors; err != nil {
			t.Fatal(err)
		}
	}
	summary, err = service.Summary(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if summary.EarnedXP != int64(habit.CompletionXP) ||
		summary.PendingPenaltyXP != initialPendingPenalty-int64(habit.MissPenalty) {
		t.Fatalf("completed summary = earned %d / pending %d",
			summary.EarnedXP, summary.PendingPenaltyXP)
	}

	if _, err := service.SetQuestIncomplete(ctx, quest.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SetQuestIncomplete(ctx, quest.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.CompleteQuest(ctx, quest.ID); err != nil {
		t.Fatal(err)
	}

	transactions, err := service.XPTransactions(ctx, 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	var questTransactionCount int
	var questNetXP int64
	for _, transaction := range transactions {
		if transaction.QuestID != nil && *transaction.QuestID == quest.ID {
			questTransactionCount++
			questNetXP += transaction.Amount
		}
	}
	if questTransactionCount != 3 || questNetXP != int64(habit.CompletionXP) {
		t.Fatalf("quest ledger has %d entries totaling %d XP, want 3 totaling %d",
			questTransactionCount, questNetXP, habit.CompletionXP)
	}
	latestPage, err := service.XPTransactions(ctx, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(latestPage) != 1 {
		t.Fatalf("latest transaction page has %d rows, want 1", len(latestPage))
	}
	olderPage, err := service.XPTransactions(ctx, 1, latestPage[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(olderPage) != 1 || olderPage[0].ID >= latestPage[0].ID {
		t.Fatalf("transaction pages are not ordered by descending ID: latest=%+v older=%+v",
			latestPage, olderPage)
	}
	profile, err := service.Profile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if profile.LifetimeXP != int64(habit.CompletionXP) {
		t.Fatalf("lifetime XP = %d, want %d", profile.LifetimeXP, habit.CompletionXP)
	}
	var currentStreak, bestStreak int
	if err := db.QueryRowContext(ctx, `
		SELECT current_streak, best_streak
		FROM habit_streaks
		WHERE habit_id = $1
	`, habit.ID).Scan(&currentStreak, &bestStreak); err != nil {
		t.Fatal(err)
	}
	if currentStreak != 1 || bestStreak != 1 {
		t.Fatalf("completed quest streak = %d / %d, want 1 / 1", currentStreak, bestStreak)
	}

	unscheduledDay := todayISOWeekday%7 + 1
	unscheduled, err := service.CreateHabit(ctx, life.HabitInput{
		Name:         "Unscheduled Today",
		Difficulty:   "Easy",
		CompletionXP: 5,
		MissPenalty:  2,
		ActiveDays:   []int{unscheduledDay},
	})
	if err != nil {
		t.Fatal(err)
	}
	inactive, err := service.CreateHabit(ctx, life.HabitInput{
		Name:         "Inactive Today",
		Difficulty:   "Easy",
		CompletionXP: 5,
		MissPenalty:  2,
		ActiveDays:   []int{1, 2, 3, 4, 5, 6, 7},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.SetHabitActive(ctx, inactive.ID, false); err != nil {
		t.Fatal(err)
	}
	quests, err = service.Quests(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := questForHabit(quests, unscheduled.ID); exists {
		t.Fatal("habit scheduled for another weekday received today's quest")
	}
	if _, exists := questForHabit(quests, inactive.ID); exists {
		t.Fatal("inactive habit received today's quest")
	}

	handler := integrationHandler(t, service, authService)
	unconfirmedFinalize := httptest.NewRecorder()
	handler.ServeHTTP(unconfirmedFinalize, httptest.NewRequest(
		http.MethodPost,
		"/api/v1/summaries/"+today.Format(time.DateOnly)+"/finalize",
		strings.NewReader(`{"confirm":false}`),
	))
	if unconfirmedFinalize.Code != http.StatusBadRequest {
		t.Fatalf("unconfirmed finalization status = %d, want %d",
			unconfirmedFinalize.Code, http.StatusBadRequest)
	}
	todayFinalize := httptest.NewRecorder()
	handler.ServeHTTP(todayFinalize, httptest.NewRequest(
		http.MethodPost,
		"/api/v1/summaries/"+today.Format(time.DateOnly)+"/finalize",
		strings.NewReader(`{"confirm":true}`),
	))
	if todayFinalize.Code != http.StatusConflict {
		t.Fatalf("today finalization status = %d, want %d",
			todayFinalize.Code, http.StatusConflict)
	}

	profileResponse := httptest.NewRecorder()
	handler.ServeHTTP(profileResponse, httptest.NewRequest(http.MethodGet, "/api/v1/player/profile", nil))
	if profileResponse.Code != http.StatusOK {
		t.Fatalf("profile endpoint status = %d, want %d: %s",
			profileResponse.Code, http.StatusOK, profileResponse.Body.String())
	}
	var response struct {
		Data life.PlayerProfile `json:"data"`
	}
	if err := json.Unmarshal(profileResponse.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Data.LifetimeXP != int64(habit.CompletionXP) {
		t.Fatalf("profile API lifetime XP = %d, want %d", response.Data.LifetimeXP, habit.CompletionXP)
	}

	invalidHabit := httptest.NewRecorder()
	handler.ServeHTTP(invalidHabit, httptest.NewRequest(
		http.MethodPost,
		"/api/v1/habits",
		strings.NewReader(`{"name":"Invalid","difficulty":"Easy","completion_xp":-1,"miss_penalty":2,"active_days":[1]}`),
	))
	if invalidHabit.Code != http.StatusBadRequest {
		t.Fatalf("invalid habit API status = %d, want %d", invalidHabit.Code, http.StatusBadRequest)
	}
}

func TestFinalizationAndHistoricalCorrections(t *testing.T) {
	db, repository, service, authService, accountID := integrationDatabase(t)
	ctx := life.WithAccountID(context.Background(), accountID)

	player, err := repository.PlayerForUser(ctx, accountID)
	if err != nil {
		t.Fatal(err)
	}
	location, err := time.LoadLocation(player.Timezone)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().In(location)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, location)
	yesterday := today.AddDate(0, 0, -1)

	if _, err := service.FinalizeDay(ctx, today.Format(time.DateOnly), true); err != life.ErrFinalizeDate {
		t.Fatalf("finalizing today error = %v, want ErrFinalizeDate", err)
	}
	if _, err := service.FinalizeDay(ctx, yesterday.Format(time.DateOnly), false); !errors.Is(err, life.ErrInvalidInput) {
		t.Fatalf("unconfirmed finalization error = %v, want ErrInvalidInput", err)
	}

	habit, err := service.CreateHabit(ctx, life.HabitInput{
		Name:         "Historical Finalization",
		Difficulty:   "Hard",
		CompletionXP: 20,
		MissPenalty:  7,
		ActiveDays:   []int{1, 2, 3, 4, 5, 6, 7},
		StartDate:    yesterday.Format(time.DateOnly),
	})
	if err != nil {
		t.Fatal(err)
	}
	quests, err := service.Quests(ctx, yesterday.Format(time.DateOnly))
	if err != nil {
		t.Fatal(err)
	}
	quest, exists := questForHabit(quests, habit.ID)
	if !exists {
		t.Fatal("historical scheduled habit did not receive a quest")
	}

	handler := integrationHandler(t, service, authService)
	finalizeResponses := []*httptest.ResponseRecorder{
		httptest.NewRecorder(),
		httptest.NewRecorder(),
	}
	var finalizeWait sync.WaitGroup
	for _, response := range finalizeResponses {
		finalizeWait.Add(1)
		go func(response *httptest.ResponseRecorder) {
			defer finalizeWait.Done()
			handler.ServeHTTP(response, httptest.NewRequest(
				http.MethodPost,
				"/api/v1/summaries/"+yesterday.Format(time.DateOnly)+"/finalize",
				strings.NewReader(`{"confirm":true}`),
			))
		}(response)
	}
	finalizeWait.Wait()
	successCount, conflictCount := 0, 0
	var finalizeResponse *httptest.ResponseRecorder
	for _, response := range finalizeResponses {
		switch response.Code {
		case http.StatusOK:
			successCount++
			finalizeResponse = response
		case http.StatusConflict:
			conflictCount++
		default:
			t.Fatalf("finalize endpoint status = %d, want one success and one conflict: %s",
				response.Code, response.Body.String())
		}
	}
	if successCount != 1 || conflictCount != 1 {
		t.Fatalf("concurrent finalization returned %d successes and %d conflicts, want 1 each",
			successCount, conflictCount)
	}
	var finalizedResponse struct {
		Data life.DailySummary `json:"data"`
	}
	if err := json.Unmarshal(finalizeResponse.Body.Bytes(), &finalizedResponse); err != nil {
		t.Fatal(err)
	}
	finalized := finalizedResponse.Data
	if !finalized.Finalized || finalized.MissedQuests != 1 ||
		finalized.PendingPenaltyXP != 0 || finalized.AppliedPenaltyXP != 7 ||
		finalized.NetXP != -7 {
		t.Fatalf("finalized summary = %+v", finalized)
	}
	if _, err := service.FinalizeDay(ctx, yesterday.Format(time.DateOnly), true); err != life.ErrFinalized {
		t.Fatalf("repeated finalization error = %v, want ErrFinalized", err)
	}

	transactions, err := service.XPTransactions(ctx, 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	var penalties int
	for _, transaction := range transactions {
		if transaction.QuestID != nil && *transaction.QuestID == quest.ID &&
			transaction.Type == "QUEST_PENALTY" {
			penalties++
			if transaction.Amount != -7 {
				t.Fatalf("penalty amount = %d, want -7", transaction.Amount)
			}
		}
	}
	if penalties != 1 {
		t.Fatalf("penalty transaction count = %d, want 1", penalties)
	}

	correctionResponse := httptest.NewRecorder()
	handler.ServeHTTP(correctionResponse, httptest.NewRequest(
		http.MethodPatch,
		fmt.Sprintf("/api/v1/quests/%d/correction", quest.ID),
		strings.NewReader(`{"completed":true,"reason":"I completed this quest"}`),
	))
	if correctionResponse.Code != http.StatusOK {
		t.Fatalf("correction endpoint status = %d, want %d: %s",
			correctionResponse.Code, http.StatusOK, correctionResponse.Body.String())
	}
	var correctedResponse struct {
		Data life.QuestCorrectionResult `json:"data"`
	}
	if err := json.Unmarshal(correctionResponse.Body.Bytes(), &correctedResponse); err != nil {
		t.Fatal(err)
	}
	corrected := correctedResponse.Data
	if !corrected.Quest.Completed || !corrected.Summary.Finalized ||
		corrected.Summary.CompletedQuests != 1 || corrected.Summary.MissedQuests != 0 ||
		corrected.Summary.AppliedPenaltyXP != 0 || corrected.Summary.EarnedXP != 20 ||
		corrected.Summary.NetXP != 20 {
		t.Fatalf("corrected summary = %+v", corrected)
	}
	if corrected.Correction == nil || corrected.Correction.XPDelta != 27 ||
		corrected.Correction.CompletionXPDelta != 20 || corrected.Correction.PenaltyXPDelta != 7 {
		t.Fatalf("correction ledger reconciliation = %+v", corrected.Correction)
	}
	var currentStreak, bestStreak int
	if err := db.QueryRowContext(ctx, `
		SELECT current_streak, best_streak
		FROM habit_streaks
		WHERE habit_id = $1
	`, habit.ID).Scan(&currentStreak, &bestStreak); err != nil {
		t.Fatal(err)
	}
	if currentStreak != 1 || bestStreak != 1 {
		t.Fatalf("corrected streak = %d / %d, want 1 / 1", currentStreak, bestStreak)
	}

	correctionHistoryResponse := httptest.NewRecorder()
	handler.ServeHTTP(correctionHistoryResponse, httptest.NewRequest(
		http.MethodGet,
		fmt.Sprintf("/api/v1/quests/%d/corrections", quest.ID),
		nil,
	))
	if correctionHistoryResponse.Code != http.StatusOK {
		t.Fatalf("correction history endpoint status = %d, want %d",
			correctionHistoryResponse.Code, http.StatusOK)
	}
	var historyResponse struct {
		Data []life.QuestCorrection `json:"data"`
	}
	if err := json.Unmarshal(correctionHistoryResponse.Body.Bytes(), &historyResponse); err != nil {
		t.Fatal(err)
	}
	corrections := historyResponse.Data
	if len(corrections) != 1 || corrections[0].Reason != "I completed this quest" ||
		corrections[0].XPTransactionID == nil {
		t.Fatalf("correction audit history = %+v", corrections)
	}

	if _, err := service.CompleteQuest(ctx, quest.ID); err != life.ErrFinalized {
		t.Fatalf("ordinary edit on finalized day error = %v, want ErrFinalized", err)
	}
	noChange, err := service.CorrectQuest(ctx, quest.ID, true, "No state change")
	if err != nil {
		t.Fatal(err)
	}
	if noChange.Correction != nil {
		t.Fatalf("no-op correction created an audit row: %+v", noChange.Correction)
	}

	reverted, err := service.CorrectQuest(ctx, quest.ID, false, "Correcting the correction")
	if err != nil {
		t.Fatal(err)
	}
	if reverted.Correction == nil || reverted.Correction.XPDelta != -27 ||
		reverted.Summary.MissedQuests != 1 || reverted.Summary.AppliedPenaltyXP != 7 ||
		reverted.Summary.NetXP != -7 {
		t.Fatalf("reverted correction = %+v", reverted)
	}
	if err := db.QueryRowContext(ctx, `
		SELECT current_streak, best_streak
		FROM habit_streaks
		WHERE habit_id = $1
	`, habit.ID).Scan(&currentStreak, &bestStreak); err != nil {
		t.Fatal(err)
	}
	if currentStreak != 0 || bestStreak != 0 {
		t.Fatalf("reverted streak = %d / %d, want 0 / 0", currentStreak, bestStreak)
	}
	corrections, err = service.QuestCorrections(ctx, quest.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(corrections) != 2 {
		t.Fatalf("correction history has %d records, want 2", len(corrections))
	}

	olderDate := today.AddDate(0, 0, -3)
	olderHabit, err := service.CreateHabit(ctx, life.HabitInput{
		Name:         "Outside Correction Window",
		Difficulty:   "Easy",
		CompletionXP: 5,
		MissPenalty:  2,
		ActiveDays:   []int{1, 2, 3, 4, 5, 6, 7},
		StartDate:    olderDate.Format(time.DateOnly),
	})
	if err != nil {
		t.Fatal(err)
	}
	olderQuests, err := service.Quests(ctx, olderDate.Format(time.DateOnly))
	if err != nil {
		t.Fatal(err)
	}
	olderQuest, exists := questForHabit(olderQuests, olderHabit.ID)
	if !exists {
		t.Fatal("older scheduled habit did not receive its quest")
	}
	if _, err := service.CorrectQuest(ctx, olderQuest.ID, true, "Too old"); err != life.ErrDateLocked {
		t.Fatalf("out-of-window correction error = %v, want ErrDateLocked", err)
	}
}

func TestStreakCountsScheduledOpportunitiesAndRecalculates(t *testing.T) {
	db, repository, service, _, accountID := integrationDatabase(t)
	ctx := life.WithAccountID(context.Background(), accountID)

	player, err := repository.PlayerForUser(ctx, accountID)
	if err != nil {
		t.Fatal(err)
	}
	location, err := time.LoadLocation(player.Timezone)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().In(location)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, location)
	firstOpportunity := today.AddDate(0, 0, -2)
	firstWeekday := int(firstOpportunity.Weekday())
	todayWeekday := int(today.Weekday())
	if firstWeekday == 0 {
		firstWeekday = 7
	}
	if todayWeekday == 0 {
		todayWeekday = 7
	}

	habit, err := service.CreateHabit(ctx, life.HabitInput{
		Name:         "Scheduled Opportunity Streak",
		Difficulty:   "Easy",
		CompletionXP: 5,
		MissPenalty:  2,
		ActiveDays:   []int{firstWeekday, todayWeekday},
		StartDate:    firstOpportunity.Format(time.DateOnly),
	})
	if err != nil {
		t.Fatal(err)
	}
	firstDayQuests, err := service.Quests(ctx, firstOpportunity.Format(time.DateOnly))
	if err != nil {
		t.Fatal(err)
	}
	firstQuest, exists := questForHabit(firstDayQuests, habit.ID)
	if !exists {
		t.Fatal("first scheduled opportunity did not generate a quest")
	}
	if _, err := service.CorrectQuest(ctx, firstQuest.ID, true, "Completed first opportunity"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.FinalizeDay(ctx, firstOpportunity.Format(time.DateOnly), true); err != nil {
		t.Fatal(err)
	}

	middleDay := today.AddDate(0, 0, -1)
	middleDayQuests, err := service.Quests(ctx, middleDay.Format(time.DateOnly))
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := questForHabit(middleDayQuests, habit.ID); exists {
		t.Fatal("unscheduled calendar day generated a quest")
	}
	todayQuests, err := service.Quests(ctx, today.Format(time.DateOnly))
	if err != nil {
		t.Fatal(err)
	}
	todayQuest, exists := questForHabit(todayQuests, habit.ID)
	if !exists {
		t.Fatal("today's scheduled opportunity did not generate a quest")
	}
	if _, err := service.CompleteQuest(ctx, todayQuest.ID); err != nil {
		t.Fatal(err)
	}

	var currentStreak, bestStreak int
	if err := db.QueryRowContext(ctx, `
		SELECT current_streak, best_streak
		FROM habit_streaks
		WHERE habit_id = $1
	`, habit.ID).Scan(&currentStreak, &bestStreak); err != nil {
		t.Fatal(err)
	}
	if currentStreak != 2 || bestStreak != 2 {
		t.Fatalf("streak across unscheduled day = %d / %d, want 2 / 2", currentStreak, bestStreak)
	}

	if _, err := db.ExecContext(ctx, `
		INSERT INTO streak_milestone_config (milestone_days, reward_xp)
		VALUES (2, 25)
	`); err != nil {
		t.Fatal(err)
	}
	var currentInstanceID int64
	if err := db.QueryRowContext(ctx, `
		SELECT current_instance_id
		FROM habit_streaks
		WHERE habit_id = $1
	`, habit.ID).Scan(&currentInstanceID); err != nil {
		t.Fatal(err)
	}
	var rewardTransactionID int64
	if err := db.QueryRowContext(ctx, `
		INSERT INTO xp_transactions (
			player_id, transaction_type, amount, habit_id, streak_instance_id,
			streak_milestone_days, related_date, description, idempotency_key
		)
		VALUES ($1, 'STREAK_REWARD', 25, $2, $3, 2, $4,
			'Test milestone claim', 'test-streak-reward')
		RETURNING id
	`, player.ID, habit.ID, currentInstanceID, today.Format(time.DateOnly)).Scan(&rewardTransactionID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO streak_reward_claims (
			player_id, habit_id, streak_instance_id, milestone_days,
			reward_xp, xp_transaction_id
		)
		VALUES ($1, $2, $3, 2, 25, $4)
	`, player.ID, habit.ID, currentInstanceID, rewardTransactionID); err != nil {
		t.Fatal(err)
	}

	if _, err := service.CorrectQuest(ctx, firstQuest.ID, false, "Correcting first opportunity"); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `
		SELECT current_streak, best_streak
		FROM habit_streaks
		WHERE habit_id = $1
	`, habit.ID).Scan(&currentStreak, &bestStreak); err != nil {
		t.Fatal(err)
	}
	if currentStreak != 1 || bestStreak != 1 {
		t.Fatalf("streak after historical correction = %d / %d, want 1 / 1",
			currentStreak, bestStreak)
	}
	var rewardActive bool
	if err := db.QueryRowContext(ctx, `
		SELECT reward_active
		FROM streak_reward_claims
		WHERE streak_instance_id = $1 AND milestone_days = 2
	`, currentInstanceID).Scan(&rewardActive); err != nil {
		t.Fatal(err)
	}
	if rewardActive {
		t.Fatal("invalidated streak reward remained active")
	}
	var rewardAdjustmentCount int
	var rewardAdjustmentXP int64
	if err := db.QueryRowContext(ctx, `
		SELECT count(*), COALESCE(sum(t.amount), 0)
		FROM streak_reward_adjustments a
		JOIN xp_transactions t ON t.id = a.xp_transaction_id
		WHERE a.claim_id = (
			SELECT id FROM streak_reward_claims WHERE streak_instance_id = $1
		)
	`, currentInstanceID).Scan(&rewardAdjustmentCount, &rewardAdjustmentXP); err != nil {
		t.Fatal(err)
	}
	if rewardAdjustmentCount != 1 || rewardAdjustmentXP != -25 {
		t.Fatalf("reward adjustment count/XP = %d/%d, want 1/-25",
			rewardAdjustmentCount, rewardAdjustmentXP)
	}

	if _, err := service.CorrectQuest(ctx, firstQuest.ID, true, "Restoring first opportunity"); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `
		SELECT current_streak, best_streak
		FROM habit_streaks
		WHERE habit_id = $1
	`, habit.ID).Scan(&currentStreak, &bestStreak); err != nil {
		t.Fatal(err)
	}
	if currentStreak != 2 || bestStreak != 2 {
		t.Fatalf("restored streak = %d / %d, want 2 / 2", currentStreak, bestStreak)
	}
	if err := db.QueryRowContext(ctx, `
		SELECT reward_active
		FROM streak_reward_claims
		WHERE streak_instance_id = $1 AND milestone_days = 2
	`, currentInstanceID).Scan(&rewardActive); err != nil {
		t.Fatal(err)
	}
	if !rewardActive {
		t.Fatal("revalidated streak reward was not restored")
	}
	if err := db.QueryRowContext(ctx, `
		SELECT count(*), COALESCE(sum(t.amount), 0)
		FROM streak_reward_adjustments a
		JOIN xp_transactions t ON t.id = a.xp_transaction_id
		WHERE a.claim_id = (
			SELECT id FROM streak_reward_claims WHERE streak_instance_id = $1
		)
	`, currentInstanceID).Scan(&rewardAdjustmentCount, &rewardAdjustmentXP); err != nil {
		t.Fatal(err)
	}
	if rewardAdjustmentCount != 2 || rewardAdjustmentXP != 0 {
		t.Fatalf("restored reward adjustment count/XP = %d/%d, want 2/0",
			rewardAdjustmentCount, rewardAdjustmentXP)
	}
}

func TestStreakRewardClaimAndProgression(t *testing.T) {
	_, repository, service, authService, accountID := integrationDatabase(t)
	ctx := life.WithAccountID(context.Background(), accountID)

	player, err := repository.PlayerForUser(ctx, accountID)
	if err != nil {
		t.Fatal(err)
	}
	location, err := time.LoadLocation(player.Timezone)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().In(location)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, location)
	firstDay := today.AddDate(0, 0, -2)
	habit, err := service.CreateHabit(ctx, life.HabitInput{
		Name:         "Claimable Streak",
		Difficulty:   "Easy",
		CompletionXP: 5,
		MissPenalty:  2,
		ActiveDays:   []int{1, 2, 3, 4, 5, 6, 7},
		StartDate:    firstDay.Format(time.DateOnly),
	})
	if err != nil {
		t.Fatal(err)
	}

	for offset := 2; offset >= 0; offset-- {
		date := today.AddDate(0, 0, -offset)
		quests, err := service.Quests(ctx, date.Format(time.DateOnly))
		if err != nil {
			t.Fatal(err)
		}
		quest, exists := questForHabit(quests, habit.ID)
		if !exists {
			t.Fatalf("habit did not receive a quest for %s", date.Format(time.DateOnly))
		}
		if offset == 0 {
			if _, err := service.CompleteQuest(ctx, quest.ID); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if _, err := service.CorrectQuest(
			ctx, quest.ID, true, "Completed scheduled opportunity",
		); err != nil {
			t.Fatal(err)
		}
		if _, err := service.FinalizeDay(ctx, date.Format(time.DateOnly), true); err != nil {
			t.Fatal(err)
		}
	}

	streak, err := service.Streak(ctx, habit.ID)
	if err != nil {
		t.Fatal(err)
	}
	if streak.CurrentStreak != 3 || streak.BestStreak != 3 ||
		streak.NextMilestoneDays == nil || *streak.NextMilestoneDays != 5 ||
		streak.NextMilestoneRewardXP == nil || *streak.NextMilestoneRewardXP != 15 ||
		streak.ProgressToNextMilestone == nil || *streak.ProgressToNextMilestone != 0 {
		t.Fatalf("streak read = %+v", streak)
	}

	rewards, err := service.StreakRewards(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rewards) != 1 || rewards[0].HabitID != habit.ID ||
		rewards[0].MilestoneDays != 3 || rewards[0].RewardXP != 10 ||
		rewards[0].StreakLength != 3 {
		t.Fatalf("claimable rewards = %+v", rewards)
	}

	handler := integrationHandler(t, service, authService)
	streakResponse := httptest.NewRecorder()
	handler.ServeHTTP(streakResponse, httptest.NewRequest(
		http.MethodGet,
		fmt.Sprintf("/api/v1/streaks/%d", habit.ID),
		nil,
	))
	if streakResponse.Code != http.StatusOK {
		t.Fatalf("streak endpoint status = %d: %s", streakResponse.Code, streakResponse.Body.String())
	}
	var streakBody struct {
		Data life.Streak `json:"data"`
	}
	if err := json.Unmarshal(streakResponse.Body.Bytes(), &streakBody); err != nil {
		t.Fatal(err)
	}
	if streakBody.Data.CurrentStreak != 3 || streakBody.Data.BestStreak != 3 {
		t.Fatalf("streak endpoint data = %+v", streakBody.Data)
	}

	rewardsResponse := httptest.NewRecorder()
	handler.ServeHTTP(rewardsResponse, httptest.NewRequest(
		http.MethodGet, "/api/v1/streaks/rewards", nil,
	))
	if rewardsResponse.Code != http.StatusOK {
		t.Fatalf("streak rewards endpoint status = %d: %s",
			rewardsResponse.Code, rewardsResponse.Body.String())
	}
	var rewardsBody struct {
		Data []life.StreakReward `json:"data"`
	}
	if err := json.Unmarshal(rewardsResponse.Body.Bytes(), &rewardsBody); err != nil {
		t.Fatal(err)
	}
	if len(rewardsBody.Data) != 1 || rewardsBody.Data[0].ID != rewards[0].ID {
		t.Fatalf("streak rewards endpoint data = %+v", rewardsBody.Data)
	}

	const concurrentClaims = 6
	responses := make([]*httptest.ResponseRecorder, concurrentClaims)
	var claimWait sync.WaitGroup
	for index := range responses {
		responses[index] = httptest.NewRecorder()
		claimWait.Add(1)
		go func(response *httptest.ResponseRecorder) {
			defer claimWait.Done()
			handler.ServeHTTP(response, httptest.NewRequest(
				http.MethodPost,
				"/api/v1/streaks/rewards/"+rewards[0].ID+"/claim",
				nil,
			))
		}(responses[index])
	}
	claimWait.Wait()

	successes, conflicts := 0, 0
	var claimed life.StreakRewardClaim
	for _, response := range responses {
		switch response.Code {
		case http.StatusCreated:
			successes++
			var body struct {
				Data life.StreakRewardClaim `json:"data"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			claimed = body.Data
		case http.StatusConflict:
			conflicts++
		default:
			t.Fatalf("claim endpoint returned %d: %s", response.Code, response.Body.String())
		}
	}
	if successes != 1 || conflicts != concurrentClaims-1 {
		t.Fatalf("concurrent claims returned %d successes and %d conflicts, want 1 and %d",
			successes, conflicts, concurrentClaims-1)
	}
	if claimed.HabitID != habit.ID || claimed.StreakInstanceID != *streak.CurrentStreakInstanceID ||
		claimed.MilestoneDays != 3 || claimed.RewardXP != 10 || claimed.XPTransactionID == 0 {
		t.Fatalf("claim response = %+v", claimed)
	}

	rewards, err = service.StreakRewards(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rewards) != 0 {
		t.Fatalf("claimed reward remained available: %+v", rewards)
	}
	profile, err := service.Profile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if profile.LifetimeXP != 25 {
		t.Fatalf("lifetime XP after reward claim = %d, want 25", profile.LifetimeXP)
	}
	transactions, err := service.XPTransactions(ctx, 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	rewardTransactions := 0
	for _, transaction := range transactions {
		if transaction.Type == "STREAK_REWARD" {
			rewardTransactions++
			if transaction.Amount != 10 {
				t.Fatalf("streak reward transaction amount = %d, want 10", transaction.Amount)
			}
		}
	}
	if rewardTransactions != 1 {
		t.Fatalf("streak reward transaction count = %d, want 1", rewardTransactions)
	}
}

func TestAnalyticsEndpointsAndAggregations(t *testing.T) {
	_, repository, service, authService, accountID := integrationDatabase(t)
	ctx := life.WithAccountID(context.Background(), accountID)

	player, err := repository.PlayerForUser(ctx, accountID)
	if err != nil {
		t.Fatal(err)
	}
	location, err := time.LoadLocation(player.Timezone)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().In(location)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, location)
	from := today.AddDate(0, 0, -6)
	habit, err := service.CreateHabit(ctx, life.HabitInput{
		Name:         "Analytics Scheduled Habit",
		Difficulty:   "Easy",
		CompletionXP: 12,
		MissPenalty:  4,
		ActiveDays:   []int{1, 2, 3, 4, 5, 6, 7},
		StartDate:    from.Format(time.DateOnly),
	})
	if err != nil {
		t.Fatal(err)
	}

	for offset := 6; offset >= 1; offset-- {
		date := today.AddDate(0, 0, -offset)
		quests, err := service.Quests(ctx, date.Format(time.DateOnly))
		if err != nil {
			t.Fatal(err)
		}
		quest, exists := questForHabit(quests, habit.ID)
		if !exists {
			t.Fatalf("habit quest missing for %s", date.Format(time.DateOnly))
		}
		if offset == 1 {
			if _, err := service.CorrectQuest(ctx, quest.ID, true, "Recorded completed quest"); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := service.FinalizeDay(ctx, date.Format(time.DateOnly), true); err != nil {
			t.Fatal(err)
		}
	}
	todayQuests, err := service.Quests(ctx, today.Format(time.DateOnly))
	if err != nil {
		t.Fatal(err)
	}
	todayQuest, exists := questForHabit(todayQuests, habit.ID)
	if !exists {
		t.Fatal("today's analytics habit quest is missing")
	}
	if _, err := service.CompleteQuest(ctx, todayQuest.ID); err != nil {
		t.Fatal(err)
	}

	fromDate := from.Format(time.DateOnly)
	toDate := today.Format(time.DateOnly)
	daily, err := service.DailyAnalytics(ctx, fromDate, toDate)
	if err != nil {
		t.Fatal(err)
	}
	if len(daily) != 7 {
		t.Fatalf("daily analytics returned %d days, want 7", len(daily))
	}
	var yesterday life.DailyAnalytics
	for _, day := range daily {
		if day.Date == today.AddDate(0, 0, -1).Format(time.DateOnly) {
			yesterday = day
		}
	}
	if yesterday.ScheduledQuests != 1 || yesterday.CompletedQuests != 1 ||
		yesterday.MissedQuests != 0 || yesterday.CompletionRate != 100 ||
		yesterday.QuestEarnedXP != 12 || yesterday.DailyNetXP != 12 {
		t.Fatalf("yesterday analytics = %+v", yesterday)
	}

	weekly, err := service.WeeklyAnalytics(ctx, fromDate, toDate)
	if err != nil {
		t.Fatal(err)
	}
	if len(weekly) != 2 {
		t.Fatalf("weekly analytics returned %d periods, want 2", len(weekly))
	}
	var weeklyScheduled, weeklyCompleted int
	for _, period := range weekly {
		weeklyScheduled += period.ScheduledQuests
		weeklyCompleted += period.CompletedQuests
	}
	var dailyScheduled, dailyCompleted int
	for _, day := range daily {
		dailyScheduled += day.ScheduledQuests
		dailyCompleted += day.CompletedQuests
	}
	if weeklyScheduled != dailyScheduled || weeklyCompleted != dailyCompleted {
		t.Fatalf("weekly totals = %d/%d, daily totals = %d/%d",
			weeklyScheduled, weeklyCompleted, dailyScheduled, dailyCompleted)
	}

	monthly, err := service.MonthlyAnalytics(ctx, fromDate, toDate)
	if err != nil {
		t.Fatal(err)
	}
	if len(monthly) != 1 || monthly[0].PeriodStart != fromDate ||
		monthly[0].PeriodEnd != toDate ||
		monthly[0].ScheduledQuests != dailyScheduled ||
		monthly[0].CompletedQuests != dailyCompleted {
		t.Fatalf("monthly analytics = %+v", monthly)
	}

	habits, err := service.HabitAnalytics(ctx, fromDate, toDate)
	if err != nil {
		t.Fatal(err)
	}
	var habitStats *life.HabitAnalytics
	for index := range habits {
		if habits[index].HabitID == habit.ID {
			habitStats = &habits[index]
			break
		}
	}
	if habitStats == nil || habitStats.ScheduledQuests != 7 ||
		habitStats.CompletedQuests != 2 || habitStats.MissedQuests != 5 ||
		habitStats.CompletionRate != 28.57 || habitStats.EarnedXP != 24 ||
		habitStats.AppliedPenaltyXP != 20 || habitStats.CurrentStreak != 2 ||
		habitStats.BestStreak != 2 {
		t.Fatalf("habit analytics = %+v", habitStats)
	}

	handler := integrationHandler(t, service, authService)
	for _, path := range []string{
		"/api/v1/analytics/daily?from=" + fromDate + "&to=" + toDate,
		"/api/v1/analytics/weekly?from=" + fromDate + "&to=" + toDate,
		"/api/v1/analytics/monthly?from=" + fromDate + "&to=" + toDate,
		"/api/v1/analytics/habits?from=" + fromDate + "&to=" + toDate,
	} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != http.StatusOK {
			t.Errorf("%s returned %d: %s", path, response.Code, response.Body.String())
		}
	}

	invalidRange := httptest.NewRecorder()
	handler.ServeHTTP(invalidRange, httptest.NewRequest(
		http.MethodGet, "/api/v1/analytics/daily?to="+toDate, nil,
	))
	if invalidRange.Code != http.StatusBadRequest {
		t.Fatalf("missing analytics start date status = %d, want %d",
			invalidRange.Code, http.StatusBadRequest)
	}
	if _, err := service.DailyAnalytics(
		ctx, today.AddDate(0, 0, 1).Format(time.DateOnly), today.Format(time.DateOnly),
	); !errors.Is(err, life.ErrInvalidInput) {
		t.Fatalf("reversed analytics date error = %v, want invalid input", err)
	}
	if _, err := service.DailyAnalytics(
		ctx, "2025-01-01", "2026-01-02",
	); !errors.Is(err, life.ErrInvalidInput) {
		t.Fatalf("overlong analytics range error = %v, want invalid input", err)
	}
}

func TestAnalyticsEarnedXPReflectsReversedCompletions(t *testing.T) {
	db, _, service, _, accountID := integrationDatabase(t)
	ctx := life.WithAccountID(context.Background(), accountID)

	player, err := service.Profile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	habits := []life.HabitInput{
		{
			Name:         "Analytics Reversal Five XP",
			Difficulty:   "Easy",
			CompletionXP: 5,
			MissPenalty:  2,
			ActiveDays:   []int{1, 2, 3, 4, 5, 6, 7},
		},
		{
			Name:         "Analytics Reversal Ten XP",
			Difficulty:   "Medium",
			CompletionXP: 10,
			MissPenalty:  5,
			ActiveDays:   []int{1, 2, 3, 4, 5, 6, 7},
		},
	}
	createdHabits := make([]life.Habit, 0, len(habits))
	for _, input := range habits {
		habit, err := service.CreateHabit(ctx, input)
		if err != nil {
			t.Fatal(err)
		}
		createdHabits = append(createdHabits, habit)
	}

	location, err := time.LoadLocation(player.Timezone)
	if err != nil {
		t.Fatal(err)
	}
	today := time.Now().In(location).Format(time.DateOnly)
	quests, err := service.Quests(ctx, today)
	if err != nil {
		t.Fatal(err)
	}
	var firstQuestID int64
	var firstQuestXP int64
	for _, habit := range createdHabits {
		quest, exists := questForHabit(quests, habit.ID)
		if !exists {
			t.Fatalf("quest missing for habit %q", habit.Name)
		}
		if firstQuestID == 0 {
			firstQuestID = quest.ID
			firstQuestXP = int64(quest.CompletionXP)
		}
		if _, err := service.CompleteQuest(ctx, quest.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := service.SetQuestIncomplete(ctx, quest.ID); err != nil {
			t.Fatal(err)
		}
	}

	daily, err := service.DailyAnalytics(ctx, today, today)
	if err != nil {
		t.Fatal(err)
	}
	if len(daily) != 1 || daily[0].EarnedXP != 0 ||
		daily[0].LostXP != 0 || daily[0].XPDelta != 0 {
		t.Fatalf("analytics after reverting completions = %+v, want zero earned/lost/delta", daily)
	}

	var transactionCount int
	if err := db.QueryRowContext(ctx, `
		SELECT count(*)
		FROM xp_transactions
		WHERE player_id = (SELECT id FROM players WHERE is_default)
			AND description IN ('Quest completed', 'Quest completion reversed')
	`).Scan(&transactionCount); err != nil {
		t.Fatal(err)
	}
	if transactionCount != 2*len(createdHabits) {
		t.Fatalf("audit ledger has %d transactions, want %d", transactionCount, 2*len(createdHabits))
	}

	if _, err := service.CompleteQuest(ctx, firstQuestID); err != nil {
		t.Fatal(err)
	}
	daily, err = service.DailyAnalytics(ctx, today, today)
	if err != nil {
		t.Fatal(err)
	}
	if daily[0].EarnedXP != firstQuestXP ||
		daily[0].LostXP != 0 || daily[0].XPDelta != firstQuestXP {
		t.Fatalf("analytics after a new completion = %+v, want the active reward only", daily[0])
	}
}

func TestAccountsCannotAccessEachOthersData(t *testing.T) {
	_, repository, service, authService, firstAccountID := integrationDatabase(t)
	ctx := life.WithAccountID(context.Background(), firstAccountID)
	today, err := service.Summary(ctx, "")
	if err != nil {
		t.Fatal(err)
	}

	privateHabit, err := service.CreateHabit(ctx, life.HabitInput{
		Name:         "First Account Private Quest",
		Difficulty:   "Easy",
		CompletionXP: 15,
		MissPenalty:  2,
		ActiveDays:   []int{1, 2, 3, 4, 5, 6, 7},
		StartDate:    today.Date,
	})
	if err != nil {
		t.Fatal(err)
	}
	quests, err := service.Quests(ctx, today.Date)
	if err != nil {
		t.Fatal(err)
	}
	quest, exists := questForHabit(quests, privateHabit.ID)
	if !exists {
		t.Fatal("private habit did not receive its scheduled quest")
	}
	if _, err := service.CompleteQuest(ctx, quest.ID); err != nil {
		t.Fatal(err)
	}

	secondSession, err := authService.Register(
		context.Background(),
		"second-user",
		"another-secure-pass",
		"Asia/Kolkata",
	)
	if err != nil {
		t.Fatal(err)
	}
	secondContext := life.WithAccountID(context.Background(), secondSession.Account.ID)

	firstProfile, err := service.Profile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	secondProfile, err := service.Profile(secondContext)
	if err != nil {
		t.Fatal(err)
	}
	if firstProfile.LifetimeXP != 15 || secondProfile.LifetimeXP != 0 {
		t.Fatalf("profiles share XP: first=%d second=%d", firstProfile.LifetimeXP, secondProfile.LifetimeXP)
	}
	secondHabits, err := service.Habits(secondContext)
	if err != nil {
		t.Fatal(err)
	}
	for _, habit := range secondHabits {
		if habit.ID == privateHabit.ID || habit.Name == privateHabit.Name {
			t.Fatalf("second account can see first account habit: %+v", habit)
		}
	}

	secondPlayer, err := repository.PlayerForUser(context.Background(), secondSession.Account.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repository.SetHabitActive(context.Background(), secondPlayer.ID, privateHabit.ID, false); !errors.Is(err, life.ErrNotFound) {
		t.Fatalf("cross-account habit update error = %v, want not found", err)
	}

	handler := integrationHandlerForSession(t, service, authService, secondSession)
	crossAccountMutation := httptest.NewRecorder()
	handler.ServeHTTP(crossAccountMutation, httptest.NewRequest(
		http.MethodPatch,
		fmt.Sprintf("/api/v1/habits/%d/active", privateHabit.ID),
		strings.NewReader(`{"active":false}`),
	))
	if crossAccountMutation.Code != http.StatusNotFound {
		t.Fatalf("cross-account mutation status = %d, want %d: %s",
			crossAccountMutation.Code, http.StatusNotFound, crossAccountMutation.Body.String())
	}

	profileResponse := httptest.NewRecorder()
	profileRequest := httptest.NewRequest(http.MethodGet, "/api/v1/player/profile", nil)
	profileRequest.Header.Set("X-User-ID", fmt.Sprint(firstAccountID))
	profileRequest.AddCookie(&http.Cookie{Name: "lifeos_session", Value: secondSession.Token})
	httpapi.New(service, authService, nil, httpapi.Config{}).Handler().ServeHTTP(profileResponse, profileRequest)
	var response struct {
		Data life.PlayerProfile `json:"data"`
	}
	if err := json.Unmarshal(profileResponse.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if profileResponse.Code != http.StatusOK || response.Data.LifetimeXP != 0 {
		t.Fatalf("client-supplied user id changed scope: status=%d profile=%+v",
			profileResponse.Code, response.Data)
	}

	badCSRF := httptest.NewRecorder()
	badRequest := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/habits",
		strings.NewReader(`{"name":"Rejected","difficulty":"Easy","completion_xp":1,"miss_penalty":0,"active_days":[1]}`),
	)
	badRequest.Header.Set("Origin", "http://example.com")
	badRequest.AddCookie(&http.Cookie{Name: "lifeos_session", Value: secondSession.Token})
	badRequest.Header.Set("X-CSRF-Token", "incorrect")
	httpapi.New(service, authService, nil, httpapi.Config{}).Handler().ServeHTTP(badCSRF, badRequest)
	if badCSRF.Code != http.StatusForbidden {
		t.Fatalf("invalid CSRF request status = %d, want %d", badCSRF.Code, http.StatusForbidden)
	}
}

func TestLoginCookiesCSRFAndLogout(t *testing.T) {
	_, _, service, authService, _ := integrationDatabase(t)
	handler := httpapi.New(service, authService, nil, httpapi.Config{SecureCookies: true}).Handler()

	login := httptest.NewRecorder()
	loginRequest := httptest.NewRequest(
		http.MethodPost,
		"https://example.com/api/v1/auth/login",
		strings.NewReader(`{"username":"integration-user","password":"integration-password"}`),
	)
	loginRequest.Header.Set("Origin", "https://example.com")
	handler.ServeHTTP(login, loginRequest)
	if login.Code != http.StatusOK {
		t.Fatalf("login status = %d: %s", login.Code, login.Body.String())
	}
	cookies := login.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != "__Host-lifeos_session" ||
		!cookies[0].HttpOnly || !cookies[0].Secure ||
		cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("session cookie is missing security attributes: %+v", cookies)
	}

	sessionResponse := httptest.NewRecorder()
	sessionRequest := httptest.NewRequest(http.MethodGet, "https://example.com/api/v1/auth/session", nil)
	sessionRequest.AddCookie(cookies[0])
	handler.ServeHTTP(sessionResponse, sessionRequest)
	if sessionResponse.Code != http.StatusOK {
		t.Fatalf("session endpoint status = %d: %s", sessionResponse.Code, sessionResponse.Body.String())
	}
	var sessionPayload struct {
		Data struct {
			CSRFToken string `json:"csrf_token"`
		} `json:"data"`
	}
	if err := json.Unmarshal(sessionResponse.Body.Bytes(), &sessionPayload); err != nil {
		t.Fatal(err)
	}
	if sessionPayload.Data.CSRFToken == "" {
		t.Fatal("session endpoint did not return the CSRF token")
	}

	missingCSRF := httptest.NewRecorder()
	missingRequest := httptest.NewRequest(
		http.MethodPost,
		"https://example.com/api/v1/habits",
		strings.NewReader(`{"name":"CSRF Guard","difficulty":"Easy","completion_xp":1,"miss_penalty":0,"active_days":[1]}`),
	)
	missingRequest.Header.Set("Origin", "https://example.com")
	missingRequest.AddCookie(cookies[0])
	handler.ServeHTTP(missingCSRF, missingRequest)
	if missingCSRF.Code != http.StatusForbidden {
		t.Fatalf("mutation without CSRF token status = %d, want %d", missingCSRF.Code, http.StatusForbidden)
	}

	logout := httptest.NewRecorder()
	logoutRequest := httptest.NewRequest(
		http.MethodPost,
		"https://example.com/api/v1/auth/logout",
		nil,
	)
	logoutRequest.Header.Set("Origin", "https://example.com")
	logoutRequest.Header.Set("X-CSRF-Token", sessionPayload.Data.CSRFToken)
	logoutRequest.AddCookie(cookies[0])
	handler.ServeHTTP(logout, logoutRequest)
	if logout.Code != http.StatusOK {
		t.Fatalf("logout status = %d: %s", logout.Code, logout.Body.String())
	}

	afterLogout := httptest.NewRecorder()
	profileRequest := httptest.NewRequest(http.MethodGet, "https://example.com/api/v1/player/profile", nil)
	profileRequest.AddCookie(cookies[0])
	handler.ServeHTTP(afterLogout, profileRequest)
	if afterLogout.Code != http.StatusUnauthorized {
		t.Fatalf("profile after logout status = %d, want %d", afterLogout.Code, http.StatusUnauthorized)
	}
}

func integrationDatabase(t *testing.T) (*sql.DB, *postgres.Repository, *life.Service, *auth.Service, int64) {
	t.Helper()
	dsn := os.Getenv("LIFEOS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set LIFEOS_TEST_DATABASE_URL to run PostgreSQL integration tests")
	}

	adminDB, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = adminDB.Close() })

	schema := fmt.Sprintf("lifeos_test_%d", time.Now().UnixNano())
	quotedSchema := pgx.Identifier{schema}.Sanitize()
	if _, err := adminDB.ExecContext(context.Background(), "CREATE SCHEMA "+quotedSchema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := adminDB.ExecContext(context.Background(), "DROP SCHEMA "+quotedSchema+" CASCADE"); err != nil {
			t.Errorf("drop integration schema: %v", err)
		}
	})

	connectionConfig, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	connectionConfig.RuntimeParams["search_path"] = schema
	db := stdlib.OpenDB(*connectionConfig)
	db.SetMaxOpenConns(10)
	if err := migrations.Apply(context.Background(), db); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	repository := postgres.NewRepository(db)
	authService, err := auth.NewService(repository)
	if err != nil {
		t.Fatal(err)
	}
	if err := authService.Bootstrap(context.Background(), "integration-user", "integration-password"); err != nil {
		t.Fatal(err)
	}
	account, _, err := repository.AccountByUsername(context.Background(), "integration-user")
	if err != nil {
		t.Fatal(err)
	}
	return db, repository, life.NewService(repository), authService, account.ID
}

func integrationHandler(t *testing.T, service *life.Service, authService *auth.Service) http.Handler {
	t.Helper()
	session, err := authService.Login(context.Background(), "integration-user", "integration-password")
	if err != nil {
		t.Fatal(err)
	}
	return integrationHandlerForSession(t, service, authService, session)
}

func integrationHandlerForSession(
	t *testing.T,
	service *life.Service,
	authService *auth.Service,
	session auth.Session,
) http.Handler {
	t.Helper()
	cookieName := "lifeos_session"
	cookie := &http.Cookie{Name: cookieName, Value: session.Token}
	handler := httpapi.New(service, authService, nil, httpapi.Config{}).Handler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		request := r.Clone(r.Context())
		request.AddCookie(cookie)
		if request.Method != http.MethodGet && request.Method != http.MethodHead {
			request.Header.Set("Origin", "http://example.com")
			request.Header.Set("X-CSRF-Token", session.CSRFToken)
		}
		handler.ServeHTTP(w, request)
	})
}

func questForHabit(quests []life.Quest, habitID int64) (life.Quest, bool) {
	for _, quest := range quests {
		if quest.HabitID == habitID {
			return quest, true
		}
	}
	return life.Quest{}, false
}
