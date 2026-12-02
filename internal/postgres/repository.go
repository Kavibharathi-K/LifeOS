package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"lifeos/internal/life"
)

type Repository struct {
	db *sql.DB
}

func NewRepository(db *sql.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) PlayerForUser(ctx context.Context, userID int64) (life.Player, error) {
	var player life.Player
	err := r.db.QueryRowContext(ctx, `
		SELECT id, display_name, timezone
		FROM players
		WHERE user_id = $1
	`, userID).Scan(&player.ID, &player.DisplayName, &player.Timezone)
	if errors.Is(err, sql.ErrNoRows) {
		return life.Player{}, life.ErrNotFound
	}
	return player, err
}

func (r *Repository) ProfileData(ctx context.Context, playerID int64) (life.ProfileData, error) {
	var data life.ProfileData
	err := r.db.QueryRowContext(ctx, `
		SELECT p.id, p.display_name, p.timezone,
			COALESCE(SUM(x.amount), 0)::bigint
		FROM players p
		LEFT JOIN xp_transactions x ON x.player_id = p.id
		WHERE p.id = $1
		GROUP BY p.id
	`, playerID).Scan(
		&data.Player.ID,
		&data.Player.DisplayName,
		&data.Player.Timezone,
		&data.LifetimeXP,
	)
	if err != nil {
		return life.ProfileData{}, normalizeError(err)
	}

	rows, err := r.db.QueryContext(ctx, `
		SELECT level, required_xp, rank
		FROM level_config
		ORDER BY required_xp
	`)
	if err != nil {
		return life.ProfileData{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var level life.Level
		if err := rows.Scan(&level.Number, &level.RequiredXP, &level.Rank); err != nil {
			return life.ProfileData{}, err
		}
		data.Levels = append(data.Levels, level)
	}
	return data, rows.Err()
}

func (r *Repository) ListHabits(ctx context.Context, playerID int64) ([]life.Habit, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, name, difficulty, completion_xp, miss_penalty, active,
			start_date, created_at, updated_at
		FROM habits
		WHERE player_id = $1
		ORDER BY id
	`, playerID)
	if err != nil {
		return nil, err
	}
	habits := make([]life.Habit, 0)
	habitIndexes := make(map[int64]int)
	for rows.Next() {
		var habit life.Habit
		var startDate time.Time
		if err := rows.Scan(
			&habit.ID,
			&habit.Name,
			&habit.Difficulty,
			&habit.CompletionXP,
			&habit.MissPenalty,
			&habit.Active,
			&startDate,
			&habit.CreatedAt,
			&habit.UpdatedAt,
		); err != nil {
			rows.Close()
			return nil, err
		}
		habit.StartDate = startDate.Format(time.DateOnly)
		habit.ActiveDays = make([]int, 0)
		habitIndexes[habit.ID] = len(habits)
		habits = append(habits, habit)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}

	schedules, err := r.db.QueryContext(ctx, `
		SELECT s.habit_id, s.iso_weekday
		FROM habit_schedule_days s
		JOIN habits h ON h.id = s.habit_id
		WHERE h.player_id = $1
		ORDER BY s.habit_id, s.iso_weekday
	`, playerID)
	if err != nil {
		return nil, err
	}
	defer schedules.Close()
	for schedules.Next() {
		var habitID int64
		var weekday int
		if err := schedules.Scan(&habitID, &weekday); err != nil {
			return nil, err
		}
		if index, exists := habitIndexes[habitID]; exists {
			habits[index].ActiveDays = append(habits[index].ActiveDays, weekday)
		}
	}
	return habits, schedules.Err()
}

func (r *Repository) CreateHabit(ctx context.Context, playerID int64, changes life.HabitChanges) (life.Habit, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return life.Habit{}, err
	}
	defer tx.Rollback()

	var habitID int64
	err = tx.QueryRowContext(ctx, `
		INSERT INTO habits (
			player_id, name, difficulty, completion_xp, miss_penalty, start_date
		)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id
	`, playerID, changes.Name, changes.Difficulty, changes.CompletionXP,
		changes.MissPenalty, changes.StartDate.Format(time.DateOnly)).Scan(&habitID)
	if err != nil {
		return life.Habit{}, normalizeError(err)
	}
	if err := replaceSchedule(ctx, tx, habitID, changes.ActiveDays); err != nil {
		return life.Habit{}, normalizeError(err)
	}
	if err := tx.Commit(); err != nil {
		return life.Habit{}, normalizeError(err)
	}
	return r.habit(ctx, playerID, habitID)
}

func (r *Repository) UpdateHabit(ctx context.Context, playerID, habitID int64, changes life.HabitChanges) (life.Habit, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return life.Habit{}, err
	}
	defer tx.Rollback()

	result, err := tx.ExecContext(ctx, `
		UPDATE habits
		SET name = $3, difficulty = $4, completion_xp = $5,
			miss_penalty = $6, start_date = $7, updated_at = now()
		WHERE player_id = $1 AND id = $2
	`, playerID, habitID, changes.Name, changes.Difficulty,
		changes.CompletionXP, changes.MissPenalty, changes.StartDate.Format(time.DateOnly))
	if err != nil {
		return life.Habit{}, normalizeError(err)
	}
	if err := requireOneRow(result); err != nil {
		return life.Habit{}, err
	}
	if err := replaceSchedule(ctx, tx, habitID, changes.ActiveDays); err != nil {
		return life.Habit{}, normalizeError(err)
	}
	if err := tx.Commit(); err != nil {
		return life.Habit{}, normalizeError(err)
	}
	return r.habit(ctx, playerID, habitID)
}

func (r *Repository) SetHabitActive(ctx context.Context, playerID, habitID int64, active bool) (life.Habit, error) {
	result, err := r.db.ExecContext(ctx, `
		UPDATE habits
		SET active = $3, updated_at = now()
		WHERE player_id = $1 AND id = $2
	`, playerID, habitID, active)
	if err != nil {
		return life.Habit{}, normalizeError(err)
	}
	if err := requireOneRow(result); err != nil {
		return life.Habit{}, err
	}
	return r.habit(ctx, playerID, habitID)
}

func (r *Repository) EnsureQuests(ctx context.Context, playerID int64, date time.Time) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	dateValue := date.Format(time.DateOnly)
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO daily_summaries (player_id, summary_date)
		VALUES ($1, $2)
		ON CONFLICT (player_id, summary_date) DO NOTHING
	`, playerID, dateValue); err != nil {
		return normalizeError(err)
	}

	var finalizedAt sql.NullTime
	if err := tx.QueryRowContext(ctx, `
		SELECT finalized_at
		FROM daily_summaries
		WHERE player_id = $1 AND summary_date = $2
		FOR UPDATE
	`, playerID, dateValue).Scan(&finalizedAt); err != nil {
		return normalizeError(err)
	}
	if finalizedAt.Valid {
		return tx.Commit()
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO daily_quests (
			player_id, habit_id, quest_date, completion_xp, miss_penalty
		)
		SELECT h.player_id, h.id, $2, h.completion_xp, h.miss_penalty
		FROM habits h
		JOIN habit_schedule_days s ON s.habit_id = h.id
		WHERE h.player_id = $1
			AND h.active
			AND h.start_date <= $2
			AND s.iso_weekday = EXTRACT(ISODOW FROM $2::date)::smallint
		ON CONFLICT (habit_id, quest_date) DO NOTHING
	`, playerID, dateValue); err != nil {
		return normalizeError(err)
	}
	if err := refreshSummary(ctx, tx, playerID, dateValue); err != nil {
		return err
	}
	return normalizeError(tx.Commit())
}

func (r *Repository) ListQuests(ctx context.Context, playerID int64, date time.Time) ([]life.Quest, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT q.id, q.habit_id, h.name, h.difficulty, q.quest_date,
			q.completion_xp, q.miss_penalty, q.completed_at, s.finalized_at
		FROM daily_quests q
		JOIN habits h ON h.id = q.habit_id
		JOIN daily_summaries s
			ON s.player_id = q.player_id AND s.summary_date = q.quest_date
		WHERE q.player_id = $1 AND q.quest_date = $2
		ORDER BY q.id
	`, playerID, date.Format(time.DateOnly))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	quests := make([]life.Quest, 0)
	for rows.Next() {
		quest, err := scanQuest(rows)
		if err != nil {
			return nil, err
		}
		quests = append(quests, quest)
	}
	return quests, rows.Err()
}

func (r *Repository) DailySummary(ctx context.Context, playerID int64, date time.Time) (life.DailySummary, error) {
	var summary life.DailySummary
	var summaryDate time.Time
	var finalizedAt sql.NullTime
	err := r.db.QueryRowContext(ctx, `
		SELECT summary_date, scheduled_count, completed_count, missed_count,
			earned_xp, pending_penalty_xp, applied_penalty_xp, net_xp,
			completion_rate::double precision, finalized_at
		FROM daily_summaries
		WHERE player_id = $1 AND summary_date = $2
	`, playerID, date.Format(time.DateOnly)).Scan(
		&summaryDate,
		&summary.ScheduledQuests,
		&summary.CompletedQuests,
		&summary.MissedQuests,
		&summary.EarnedXP,
		&summary.PendingPenaltyXP,
		&summary.AppliedPenaltyXP,
		&summary.NetXP,
		&summary.CompletionRate,
		&finalizedAt,
	)
	if err != nil {
		return life.DailySummary{}, normalizeError(err)
	}
	summary.Date = summaryDate.Format(time.DateOnly)
	summary.RemainingQuests = summary.ScheduledQuests - summary.CompletedQuests
	summary.Finalized = finalizedAt.Valid
	if finalizedAt.Valid {
		summary.FinalizedAt = &finalizedAt.Time
	}
	return summary, nil
}

func (r *Repository) CompleteQuest(ctx context.Context, playerID, questID int64, today string) (life.Quest, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return life.Quest{}, err
	}
	defer tx.Rollback()

	quest, finalized, err := lockedQuest(ctx, tx, playerID, questID)
	if err != nil {
		return life.Quest{}, err
	}
	if finalized {
		return life.Quest{}, life.ErrFinalized
	}
	if quest.Date != today {
		return life.Quest{}, life.ErrDateLocked
	}
	if quest.CompletedAt != nil {
		if err := tx.Commit(); err != nil {
			return life.Quest{}, err
		}
		return r.quest(ctx, playerID, questID)
	}

	var completedAt time.Time
	err = tx.QueryRowContext(ctx, `
		UPDATE daily_quests
		SET completed_at = clock_timestamp(), updated_at = now()
		WHERE id = $1
		RETURNING completed_at
	`, questID).Scan(&completedAt)
	if err != nil {
		return life.Quest{}, err
	}
	if quest.CompletionXP > 0 {
		_, err = tx.ExecContext(ctx, `
			INSERT INTO xp_transactions (
				player_id, transaction_type, amount, quest_id, habit_id,
				related_date, description, idempotency_key
			)
			VALUES ($1, 'QUEST_COMPLETION', $2, $3, $4, $5,
				'Quest completed', $6)
		`, playerID, quest.CompletionXP, questID, quest.HabitID, quest.Date,
			fmt.Sprintf("quest:%d:completion:%s", questID, completedAt.UTC().Format(time.RFC3339Nano)))
		if err != nil {
			return life.Quest{}, normalizeError(err)
		}
	}
	if err := refreshSummary(ctx, tx, playerID, quest.Date); err != nil {
		return life.Quest{}, err
	}
	if err := recalculateHabitStreak(ctx, tx, playerID, quest.HabitID, quest.Date, 0, ""); err != nil {
		return life.Quest{}, err
	}
	if err := tx.Commit(); err != nil {
		return life.Quest{}, normalizeError(err)
	}
	return r.quest(ctx, playerID, questID)
}

func (r *Repository) SetQuestIncomplete(ctx context.Context, playerID, questID int64, today string) (life.Quest, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return life.Quest{}, err
	}
	defer tx.Rollback()

	quest, finalized, err := lockedQuest(ctx, tx, playerID, questID)
	if err != nil {
		return life.Quest{}, err
	}
	if finalized {
		return life.Quest{}, life.ErrFinalized
	}
	if quest.Date != today {
		return life.Quest{}, life.ErrDateLocked
	}
	if quest.CompletedAt == nil {
		if err := tx.Commit(); err != nil {
			return life.Quest{}, err
		}
		return r.quest(ctx, playerID, questID)
	}

	completedAt := quest.CompletedAt.UTC().Format(time.RFC3339Nano)
	if _, err := tx.ExecContext(ctx, `
		UPDATE daily_quests
		SET completed_at = NULL, updated_at = now()
		WHERE id = $1
	`, questID); err != nil {
		return life.Quest{}, err
	}
	if quest.CompletionXP > 0 {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO xp_transactions (
				player_id, transaction_type, amount, quest_id, habit_id,
				related_date, description, idempotency_key
			)
			VALUES ($1, 'CORRECTION_ADJUSTMENT', $2, $3, $4, $5,
				'Quest completion reversed', $6)
		`, playerID, -quest.CompletionXP, questID, quest.HabitID, quest.Date,
			fmt.Sprintf("quest:%d:completion-reversal:%s", questID, completedAt))
		if err != nil {
			return life.Quest{}, normalizeError(err)
		}
	}
	if err := refreshSummary(ctx, tx, playerID, quest.Date); err != nil {
		return life.Quest{}, err
	}
	if err := recalculateHabitStreak(ctx, tx, playerID, quest.HabitID, quest.Date, 0, ""); err != nil {
		return life.Quest{}, err
	}
	if err := tx.Commit(); err != nil {
		return life.Quest{}, normalizeError(err)
	}
	return r.quest(ctx, playerID, questID)
}

func (r *Repository) FinalizeDay(ctx context.Context, playerID int64, date time.Time) (life.DailySummary, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return life.DailySummary{}, err
	}
	defer tx.Rollback()

	dateValue := date.Format(time.DateOnly)
	var finalizedAt sql.NullTime
	if err := tx.QueryRowContext(ctx, `
		SELECT finalized_at
		FROM daily_summaries
		WHERE player_id = $1 AND summary_date = $2
		FOR UPDATE
	`, playerID, dateValue).Scan(&finalizedAt); err != nil {
		return life.DailySummary{}, normalizeError(err)
	}
	if finalizedAt.Valid {
		return life.DailySummary{}, life.ErrFinalized
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO xp_transactions (
			player_id, transaction_type, amount, quest_id, habit_id,
			related_date, description, idempotency_key
		)
		SELECT q.player_id, 'QUEST_PENALTY', -q.miss_penalty, q.id, q.habit_id,
			q.quest_date, 'Quest missed at day finalization',
			'quest:' || q.id::text || ':penalty'
		FROM daily_quests q
		WHERE q.player_id = $1
			AND q.quest_date = $2
			AND q.completed_at IS NULL
			AND q.miss_penalty > 0
		ON CONFLICT (idempotency_key) DO NOTHING
	`, playerID, dateValue); err != nil {
		return life.DailySummary{}, normalizeError(err)
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE daily_summaries s
		SET scheduled_count = totals.scheduled_count,
			completed_count = totals.completed_count,
			missed_count = totals.scheduled_count - totals.completed_count,
			earned_xp = totals.earned_xp,
			pending_penalty_xp = 0,
			applied_penalty_xp = totals.pending_penalty_xp,
			finalized_at = clock_timestamp(),
			updated_at = now()
		FROM (
			SELECT COUNT(*)::integer AS scheduled_count,
				COUNT(*) FILTER (WHERE completed_at IS NOT NULL)::integer AS completed_count,
				COALESCE(SUM(completion_xp) FILTER (WHERE completed_at IS NOT NULL), 0)::bigint AS earned_xp,
				COALESCE(SUM(miss_penalty) FILTER (WHERE completed_at IS NULL), 0)::bigint AS pending_penalty_xp
			FROM daily_quests
			WHERE player_id = $1 AND quest_date = $2
		) totals
		WHERE s.player_id = $1 AND s.summary_date = $2
	`, playerID, dateValue); err != nil {
		return life.DailySummary{}, normalizeError(err)
	}
	if err := recalculateStreaksForDate(ctx, tx, playerID, dateValue); err != nil {
		return life.DailySummary{}, err
	}
	if err := tx.Commit(); err != nil {
		return life.DailySummary{}, normalizeError(err)
	}
	return r.DailySummary(ctx, playerID, date)
}

func (r *Repository) CorrectQuest(
	ctx context.Context,
	playerID, questID int64,
	earliestDate, today string,
	completed bool,
	reason string,
) (life.QuestCorrectionResult, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return life.QuestCorrectionResult{}, err
	}
	defer tx.Rollback()

	quest, finalized, err := lockedQuest(ctx, tx, playerID, questID)
	if err != nil {
		return life.QuestCorrectionResult{}, err
	}
	if quest.Date < earliestDate || quest.Date > today {
		return life.QuestCorrectionResult{}, life.ErrDateLocked
	}
	if quest.Completed == completed {
		if err := tx.Commit(); err != nil {
			return life.QuestCorrectionResult{}, err
		}
		return r.correctionResult(ctx, playerID, questID, quest.Date, nil)
	}

	completionDelta := int64(quest.CompletionXP)
	if !completed {
		completionDelta = -completionDelta
	}
	var penaltyDelta int64
	if finalized {
		penaltyDelta = int64(quest.MissPenalty)
		if !completed {
			penaltyDelta = -penaltyDelta
		}
	}

	var correction life.QuestCorrection
	err = tx.QueryRowContext(ctx, `
		INSERT INTO quest_corrections (
			player_id, quest_id, original_completed, corrected_completed,
			reason, completion_xp_delta, penalty_xp_delta
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id, created_at
	`, playerID, questID, quest.Completed, completed, reason,
		completionDelta, penaltyDelta).Scan(&correction.ID, &correction.CreatedAt)
	if err != nil {
		return life.QuestCorrectionResult{}, normalizeError(err)
	}
	correction.QuestID = questID
	correction.OriginalCompleted = quest.Completed
	correction.CorrectedCompleted = completed
	correction.Reason = reason
	correction.CompletionXPDelta = completionDelta
	correction.PenaltyXPDelta = penaltyDelta
	correction.XPDelta = completionDelta + penaltyDelta

	if _, err := tx.ExecContext(ctx, `
		UPDATE daily_quests
		SET completed_at = CASE WHEN $2 THEN clock_timestamp() ELSE NULL END,
			updated_at = now()
		WHERE player_id = $1 AND id = $3
	`, playerID, completed, questID); err != nil {
		return life.QuestCorrectionResult{}, normalizeError(err)
	}

	if correction.XPDelta != 0 {
		var transactionID int64
		err = tx.QueryRowContext(ctx, `
			INSERT INTO xp_transactions (
				player_id, transaction_type, amount, quest_id, habit_id,
				related_date, description, idempotency_key
			)
			VALUES ($1, 'CORRECTION_ADJUSTMENT', $2, $3, $4, $5, $6, $7)
			RETURNING id
		`, playerID, correction.XPDelta, questID, quest.HabitID, quest.Date,
			"Quest correction: "+reason,
			fmt.Sprintf("quest-correction:%d", correction.ID)).Scan(&transactionID)
		if err != nil {
			return life.QuestCorrectionResult{}, normalizeError(err)
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE quest_corrections
			SET xp_transaction_id = $2
			WHERE id = $1
		`, correction.ID, transactionID); err != nil {
			return life.QuestCorrectionResult{}, normalizeError(err)
		}
		correction.XPTransactionID = &transactionID
	}

	if err := refreshSummary(ctx, tx, playerID, quest.Date); err != nil {
		return life.QuestCorrectionResult{}, err
	}
	if err := recalculateHabitStreak(
		ctx, tx, playerID, quest.HabitID, quest.Date, correction.ID, reason,
	); err != nil {
		return life.QuestCorrectionResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return life.QuestCorrectionResult{}, normalizeError(err)
	}
	return r.correctionResult(ctx, playerID, questID, quest.Date, &correction)
}

func (r *Repository) ListQuestCorrections(ctx context.Context, playerID, questID int64) ([]life.QuestCorrection, error) {
	var exists bool
	if err := r.db.QueryRowContext(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM daily_quests WHERE player_id = $1 AND id = $2
		)
	`, playerID, questID).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, life.ErrNotFound
	}

	rows, err := r.db.QueryContext(ctx, `
		SELECT id, quest_id, original_completed, corrected_completed, reason,
			completion_xp_delta, penalty_xp_delta, xp_delta, xp_transaction_id, created_at
		FROM quest_corrections
		WHERE player_id = $1 AND quest_id = $2
		ORDER BY created_at DESC, id DESC
	`, playerID, questID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	corrections := make([]life.QuestCorrection, 0)
	for rows.Next() {
		var correction life.QuestCorrection
		var transactionID sql.NullInt64
		if err := rows.Scan(
			&correction.ID,
			&correction.QuestID,
			&correction.OriginalCompleted,
			&correction.CorrectedCompleted,
			&correction.Reason,
			&correction.CompletionXPDelta,
			&correction.PenaltyXPDelta,
			&correction.XPDelta,
			&transactionID,
			&correction.CreatedAt,
		); err != nil {
			return nil, err
		}
		if transactionID.Valid {
			correction.XPTransactionID = &transactionID.Int64
		}
		corrections = append(corrections, correction)
	}
	return corrections, rows.Err()
}

func (r *Repository) StreakData(ctx context.Context, playerID int64) ([]life.StreakData, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT h.id, h.name, COALESCE(s.current_streak, 0),
			COALESCE(s.best_streak, 0), s.current_instance_id
		FROM habits h
		LEFT JOIN habit_streaks s
			ON s.habit_id = h.id AND s.player_id = h.player_id
		WHERE h.player_id = $1
		ORDER BY h.id
	`, playerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	streaks := make([]life.StreakData, 0)
	for rows.Next() {
		var streak life.StreakData
		var currentInstanceID sql.NullInt64
		if err := rows.Scan(
			&streak.HabitID,
			&streak.HabitName,
			&streak.CurrentStreak,
			&streak.BestStreak,
			&currentInstanceID,
		); err != nil {
			return nil, err
		}
		if currentInstanceID.Valid {
			streak.CurrentStreakInstanceID = &currentInstanceID.Int64
		}
		streaks = append(streaks, streak)
	}
	return streaks, rows.Err()
}

func (r *Repository) StreakInstances(ctx context.Context, playerID int64) ([]life.StreakInstance, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT i.id, i.habit_id, h.name, i.start_date, i.length
		FROM streak_instances i
		JOIN habits h ON h.id = i.habit_id
		WHERE i.player_id = $1 AND i.is_valid
		ORDER BY i.start_date, i.id
	`, playerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	instances := make([]life.StreakInstance, 0)
	for rows.Next() {
		var instance life.StreakInstance
		var startDate time.Time
		if err := rows.Scan(
			&instance.ID,
			&instance.HabitID,
			&instance.HabitName,
			&startDate,
			&instance.Length,
		); err != nil {
			return nil, err
		}
		instance.StartDate = startDate.Format(time.DateOnly)
		instances = append(instances, instance)
	}
	return instances, rows.Err()
}

func (r *Repository) ClaimedMilestones(ctx context.Context, playerID int64) ([]life.ClaimedMilestone, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT streak_instance_id, milestone_days
		FROM streak_reward_claims
		WHERE player_id = $1
	`, playerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	claims := make([]life.ClaimedMilestone, 0)
	for rows.Next() {
		var claim life.ClaimedMilestone
		if err := rows.Scan(&claim.StreakInstanceID, &claim.MilestoneDays); err != nil {
			return nil, err
		}
		claims = append(claims, claim)
	}
	return claims, rows.Err()
}

func (r *Repository) StreakMilestoneConfiguration(ctx context.Context) (life.StreakMilestoneConfiguration, error) {
	configuration := life.StreakMilestoneConfiguration{
		Milestones: make([]life.StreakMilestone, 0),
		Extensions: make([]life.StreakMilestoneExtension, 0),
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT milestone_days, reward_xp
		FROM streak_milestone_config
		ORDER BY milestone_days
	`)
	if err != nil {
		return configuration, err
	}
	for rows.Next() {
		var milestone life.StreakMilestone
		if err := rows.Scan(&milestone.Days, &milestone.RewardXP); err != nil {
			rows.Close()
			return configuration, err
		}
		configuration.Milestones = append(configuration.Milestones, milestone)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return configuration, err
	}
	if err := rows.Close(); err != nil {
		return configuration, err
	}

	rows, err = r.db.QueryContext(ctx, `
		SELECT first_milestone_days, step_days, first_reward_xp, reward_increment_xp
		FROM streak_milestone_extensions
		ORDER BY first_milestone_days
	`)
	if err != nil {
		return configuration, err
	}
	defer rows.Close()
	for rows.Next() {
		var extension life.StreakMilestoneExtension
		if err := rows.Scan(
			&extension.FirstDays,
			&extension.StepDays,
			&extension.FirstRewardXP,
			&extension.RewardIncrement,
		); err != nil {
			return configuration, err
		}
		configuration.Extensions = append(configuration.Extensions, extension)
	}
	return configuration, rows.Err()
}

func (r *Repository) ClaimStreakReward(
	ctx context.Context,
	playerID, streakInstanceID int64,
	milestoneDays int,
) (life.StreakRewardClaim, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return life.StreakRewardClaim{}, err
	}
	defer tx.Rollback()

	var habitID int64
	var streakLength int
	var isValid bool
	err = tx.QueryRowContext(ctx, `
		SELECT habit_id, length, is_valid
		FROM streak_instances
		WHERE player_id = $1 AND id = $2
		FOR UPDATE
	`, playerID, streakInstanceID).Scan(&habitID, &streakLength, &isValid)
	if err != nil {
		return life.StreakRewardClaim{}, normalizeError(err)
	}
	if !isValid || streakLength < milestoneDays {
		return life.StreakRewardClaim{}, life.ErrRewardNotEligible
	}

	var alreadyClaimed bool
	if err := tx.QueryRowContext(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM streak_reward_claims
			WHERE streak_instance_id = $1 AND milestone_days = $2
		)
	`, streakInstanceID, milestoneDays).Scan(&alreadyClaimed); err != nil {
		return life.StreakRewardClaim{}, err
	}
	if alreadyClaimed {
		return life.StreakRewardClaim{}, life.ErrAlreadyClaimed
	}

	rewardXP, err := streakMilestoneReward(ctx, tx, milestoneDays)
	if err != nil {
		return life.StreakRewardClaim{}, err
	}
	var transactionID int64
	err = tx.QueryRowContext(ctx, `
		INSERT INTO xp_transactions (
			player_id, transaction_type, amount, habit_id,
			streak_instance_id, streak_milestone_days,
			description, idempotency_key
		)
		VALUES ($1, 'STREAK_REWARD', $2, $3, $4, $5, $6, $7)
		RETURNING id
	`, playerID, rewardXP, habitID, streakInstanceID, milestoneDays,
		fmt.Sprintf("Streak milestone reward: %d days", milestoneDays),
		fmt.Sprintf("streak-reward:%d:%d", streakInstanceID, milestoneDays),
	).Scan(&transactionID)
	if err != nil {
		return life.StreakRewardClaim{}, normalizeError(err)
	}

	var claim life.StreakRewardClaim
	err = tx.QueryRowContext(ctx, `
		INSERT INTO streak_reward_claims (
			player_id, habit_id, streak_instance_id, milestone_days,
			reward_xp, xp_transaction_id
		)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id, claimed_at
	`, playerID, habitID, streakInstanceID, milestoneDays, rewardXP, transactionID).
		Scan(&claim.ID, &claim.ClaimedAt)
	if err != nil {
		return life.StreakRewardClaim{}, normalizeError(err)
	}
	if err := tx.Commit(); err != nil {
		return life.StreakRewardClaim{}, normalizeError(err)
	}
	claim.HabitID = habitID
	claim.StreakInstanceID = streakInstanceID
	claim.MilestoneDays = milestoneDays
	claim.RewardXP = rewardXP
	claim.XPTransactionID = transactionID
	return claim, nil
}

func streakMilestoneReward(ctx context.Context, tx *sql.Tx, days int) (int64, error) {
	var rewardXP int64
	err := tx.QueryRowContext(ctx, `
		SELECT reward_xp
		FROM streak_milestone_config
		WHERE milestone_days = $1
	`, days).Scan(&rewardXP)
	if err == nil {
		return rewardXP, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	err = tx.QueryRowContext(ctx, `
		SELECT first_reward_xp::bigint
			+ (($1 - first_milestone_days)::bigint / step_days::bigint)
				* reward_increment_xp::bigint
		FROM streak_milestone_extensions
		WHERE $1 >= first_milestone_days
			AND ($1 - first_milestone_days) % step_days = 0
		ORDER BY first_milestone_days DESC
		LIMIT 1
	`, days).Scan(&rewardXP)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, life.ErrNotFound
	}
	return rewardXP, err
}

func (r *Repository) ListXPTransactions(
	ctx context.Context,
	playerID int64,
	limit int,
	beforeID int64,
) ([]life.XPTransaction, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, transaction_type, amount, quest_id, habit_id,
			related_date, description, created_at
		FROM xp_transactions
		WHERE player_id = $1
			AND ($3 = 0 OR id < $3)
		ORDER BY id DESC
		LIMIT $2
	`, playerID, limit, beforeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	transactions := make([]life.XPTransaction, 0)
	for rows.Next() {
		var transaction life.XPTransaction
		var questID, habitID sql.NullInt64
		var relatedDate sql.NullTime
		if err := rows.Scan(
			&transaction.ID,
			&transaction.Type,
			&transaction.Amount,
			&questID,
			&habitID,
			&relatedDate,
			&transaction.Description,
			&transaction.CreatedAt,
		); err != nil {
			return nil, err
		}
		if questID.Valid {
			transaction.QuestID = &questID.Int64
		}
		if habitID.Valid {
			transaction.HabitID = &habitID.Int64
		}
		if relatedDate.Valid {
			date := relatedDate.Time.Format(time.DateOnly)
			transaction.RelatedDate = &date
		}
		transactions = append(transactions, transaction)
	}
	return transactions, rows.Err()
}

func (r *Repository) habit(ctx context.Context, playerID, habitID int64) (life.Habit, error) {
	var habit life.Habit
	var startDate time.Time
	err := r.db.QueryRowContext(ctx, `
		SELECT id, name, difficulty, completion_xp, miss_penalty,
			active, start_date, created_at, updated_at
		FROM habits
		WHERE player_id = $1 AND id = $2
	`, playerID, habitID).Scan(
		&habit.ID,
		&habit.Name,
		&habit.Difficulty,
		&habit.CompletionXP,
		&habit.MissPenalty,
		&habit.Active,
		&startDate,
		&habit.CreatedAt,
		&habit.UpdatedAt,
	)
	if err != nil {
		return life.Habit{}, normalizeError(err)
	}
	habit.StartDate = startDate.Format(time.DateOnly)
	rows, err := r.db.QueryContext(ctx, `
		SELECT iso_weekday
		FROM habit_schedule_days
		WHERE habit_id = $1
		ORDER BY iso_weekday
	`, habitID)
	if err != nil {
		return life.Habit{}, err
	}
	defer rows.Close()
	habit.ActiveDays = make([]int, 0)
	for rows.Next() {
		var weekday int
		if err := rows.Scan(&weekday); err != nil {
			return life.Habit{}, err
		}
		habit.ActiveDays = append(habit.ActiveDays, weekday)
	}
	return habit, rows.Err()
}

type transaction interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func replaceSchedule(ctx context.Context, tx transaction, habitID int64, weekdays []int) error {
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM habit_schedule_days WHERE habit_id = $1
	`, habitID); err != nil {
		return err
	}
	for _, weekday := range weekdays {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO habit_schedule_days (habit_id, iso_weekday)
			VALUES ($1, $2)
		`, habitID, weekday); err != nil {
			return err
		}
	}
	return nil
}

func refreshSummary(ctx context.Context, tx transaction, playerID int64, date string) error {
	_, err := tx.ExecContext(ctx, `
		UPDATE daily_summaries s
		SET scheduled_count = totals.scheduled_count,
			completed_count = totals.completed_count,
			missed_count = CASE
				WHEN s.finalized_at IS NULL THEN 0
				ELSE totals.scheduled_count - totals.completed_count
			END,
			earned_xp = totals.earned_xp,
			pending_penalty_xp = CASE
				WHEN s.finalized_at IS NULL THEN totals.pending_penalty_xp
				ELSE 0
			END,
			applied_penalty_xp = CASE
				WHEN s.finalized_at IS NULL THEN 0
				ELSE totals.pending_penalty_xp
			END,
			updated_at = now()
		FROM (
			SELECT COUNT(*)::integer AS scheduled_count,
				COUNT(*) FILTER (WHERE completed_at IS NOT NULL)::integer AS completed_count,
				COALESCE(SUM(completion_xp) FILTER (WHERE completed_at IS NOT NULL), 0)::bigint AS earned_xp,
				COALESCE(SUM(miss_penalty) FILTER (WHERE completed_at IS NULL), 0)::bigint AS pending_penalty_xp
			FROM daily_quests
			WHERE player_id = $1 AND quest_date = $2
		) totals
		WHERE s.player_id = $1 AND s.summary_date = $2
	`, playerID, date)
	return normalizeError(err)
}

type streakRun struct {
	startDate string
	endDate   *string
	length    int
}

func recalculateStreaksForDate(ctx context.Context, tx transaction, playerID int64, date string) error {
	rows, err := tx.QueryContext(ctx, `
		SELECT DISTINCT habit_id
		FROM daily_quests
		WHERE player_id = $1 AND quest_date = $2
		ORDER BY habit_id
	`, playerID, date)
	if err != nil {
		return err
	}
	habitIDs := make([]int64, 0)
	for rows.Next() {
		var habitID int64
		if err := rows.Scan(&habitID); err != nil {
			rows.Close()
			return err
		}
		habitIDs = append(habitIDs, habitID)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, habitID := range habitIDs {
		if err := recalculateHabitStreak(ctx, tx, playerID, habitID, date, 0, ""); err != nil {
			return err
		}
	}
	return nil
}

func recalculateHabitStreak(
	ctx context.Context,
	tx transaction,
	playerID, habitID int64,
	asOfDate string,
	correctionID int64,
	reason string,
) error {
	rows, err := tx.QueryContext(ctx, `
		SELECT q.quest_date, q.completed_at, s.finalized_at
		FROM daily_quests q
		JOIN daily_summaries s
			ON s.player_id = q.player_id AND s.summary_date = q.quest_date
		WHERE q.player_id = $1 AND q.habit_id = $2
		ORDER BY q.quest_date
	`, playerID, habitID)
	if err != nil {
		return err
	}
	type opportunity struct {
		date      string
		completed bool
		finalized bool
	}
	opportunities := make([]opportunity, 0)
	for rows.Next() {
		var date time.Time
		var completedAt, finalizedAt sql.NullTime
		if err := rows.Scan(&date, &completedAt, &finalizedAt); err != nil {
			rows.Close()
			return err
		}
		opportunities = append(opportunities, opportunity{
			date:      date.Format(time.DateOnly),
			completed: completedAt.Valid,
			finalized: finalizedAt.Valid,
		})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}

	runs := make([]streakRun, 0)
	var current *streakRun
	best := 0
	for _, opportunity := range opportunities {
		if opportunity.completed {
			if current == nil {
				current = &streakRun{startDate: opportunity.date}
			}
			current.length++
			if current.length > best {
				best = current.length
			}
			continue
		}
		if opportunity.finalized && current != nil {
			endDate := opportunity.date
			current.endDate = &endDate
			runs = append(runs, *current)
			current = nil
		}
	}
	if current != nil {
		runs = append(runs, *current)
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE streak_instances
		SET is_valid = false,
			end_date = CASE
				WHEN end_date IS NULL THEN GREATEST(start_date, $2::date)
				ELSE end_date
			END,
			updated_at = now()
		WHERE player_id = $1 AND habit_id = $3
	`, playerID, asOfDate, habitID); err != nil {
		return normalizeError(err)
	}

	var currentInstanceID sql.NullInt64
	currentStreak := 0
	for _, run := range runs {
		var endDate any
		if run.endDate != nil {
			endDate = *run.endDate
		}
		var instanceID int64
		if err := tx.QueryRowContext(ctx, `
			INSERT INTO streak_instances (
				player_id, habit_id, start_date, end_date, length, is_valid
			)
			VALUES ($1, $2, $3, $4, $5, true)
			ON CONFLICT (habit_id, start_date)
			DO UPDATE SET end_date = EXCLUDED.end_date,
				length = EXCLUDED.length, is_valid = true, updated_at = now()
			RETURNING id
		`, playerID, habitID, run.startDate, endDate, run.length).Scan(&instanceID); err != nil {
			return normalizeError(err)
		}
		if run.endDate == nil {
			currentStreak = run.length
			currentInstanceID = sql.NullInt64{Int64: instanceID, Valid: true}
		}
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO habit_streaks (
			habit_id, player_id, current_streak, best_streak, current_instance_id
		)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (habit_id)
		DO UPDATE SET current_streak = EXCLUDED.current_streak,
			best_streak = EXCLUDED.best_streak,
			current_instance_id = EXCLUDED.current_instance_id,
			updated_at = now()
	`, habitID, playerID, currentStreak, best, nullableInt64(currentInstanceID)); err != nil {
		return normalizeError(err)
	}
	if correctionID != 0 {
		if err := reconcileStreakRewards(
			ctx, tx, playerID, habitID, asOfDate, correctionID, reason,
		); err != nil {
			return err
		}
	}
	return nil
}

func reconcileStreakRewards(
	ctx context.Context,
	tx transaction,
	playerID, habitID int64,
	relatedDate string,
	correctionID int64,
	reason string,
) error {
	rows, err := tx.QueryContext(ctx, `
		SELECT c.id, c.streak_instance_id, c.milestone_days, c.reward_xp,
			c.reward_active, i.is_valid, i.length
		FROM streak_reward_claims c
		JOIN streak_instances i ON i.id = c.streak_instance_id
		WHERE c.player_id = $1 AND c.habit_id = $2
		FOR UPDATE OF c
	`, playerID, habitID)
	if err != nil {
		return err
	}
	type claimState struct {
		id             int64
		instanceID     int64
		milestoneDays  int
		rewardXP       int64
		rewardActive   bool
		instanceValid  bool
		instanceLength int
	}
	claims := make([]claimState, 0)
	for rows.Next() {
		var claim claimState
		if err := rows.Scan(
			&claim.id,
			&claim.instanceID,
			&claim.milestoneDays,
			&claim.rewardXP,
			&claim.rewardActive,
			&claim.instanceValid,
			&claim.instanceLength,
		); err != nil {
			rows.Close()
			return err
		}
		claims = append(claims, claim)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}

	for _, claim := range claims {
		rewardEligible := claim.instanceValid && claim.milestoneDays <= claim.instanceLength
		if rewardEligible == claim.rewardActive {
			continue
		}
		amount := claim.rewardXP
		description := "Streak reward restored by correction: " + reason
		if !rewardEligible {
			amount = -amount
			description = "Streak reward reversed by correction: " + reason
		}
		var transactionID int64
		err := tx.QueryRowContext(ctx, `
			INSERT INTO xp_transactions (
				player_id, transaction_type, amount, habit_id,
				streak_instance_id, streak_milestone_days, related_date,
				description, idempotency_key
			)
			VALUES ($1, 'CORRECTION_ADJUSTMENT', $2, $3, $4, $5, $6, $7, $8)
			RETURNING id
		`, playerID, amount, habitID, claim.instanceID, claim.milestoneDays,
			relatedDate, description,
			fmt.Sprintf("streak-reward-correction:%d:%d", claim.id, correctionID)).
			Scan(&transactionID)
		if err != nil {
			return normalizeError(err)
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO streak_reward_adjustments (
				claim_id, correction_id, reward_was_active, reward_is_active,
				reason, xp_transaction_id
			)
			VALUES ($1, $2, $3, $4, $5, $6)
		`, claim.id, correctionID, claim.rewardActive, rewardEligible, reason, transactionID); err != nil {
			return normalizeError(err)
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE streak_reward_claims
			SET reward_active = $2
			WHERE id = $1
		`, claim.id, rewardEligible); err != nil {
			return normalizeError(err)
		}
	}
	return nil
}

func nullableInt64(value sql.NullInt64) any {
	if !value.Valid {
		return nil
	}
	return value.Int64
}

func (r *Repository) correctionResult(
	ctx context.Context,
	playerID, questID int64,
	date string,
	correction *life.QuestCorrection,
) (life.QuestCorrectionResult, error) {
	quest, err := r.quest(ctx, playerID, questID)
	if err != nil {
		return life.QuestCorrectionResult{}, err
	}
	summaryDate, err := time.Parse(time.DateOnly, date)
	if err != nil {
		return life.QuestCorrectionResult{}, err
	}
	summary, err := r.DailySummary(ctx, playerID, summaryDate)
	if err != nil {
		return life.QuestCorrectionResult{}, err
	}
	return life.QuestCorrectionResult{
		Quest:      quest,
		Summary:    summary,
		Correction: correction,
	}, nil
}

func lockedQuest(ctx context.Context, tx *sql.Tx, playerID, questID int64) (life.Quest, bool, error) {
	var quest life.Quest
	var completedAt, finalizedAt sql.NullTime
	var questDate time.Time
	err := tx.QueryRowContext(ctx, `
		SELECT q.id, q.habit_id, h.name, h.difficulty, q.quest_date,
			q.completion_xp, q.miss_penalty, q.completed_at, s.finalized_at
		FROM daily_quests q
		JOIN habits h ON h.id = q.habit_id
		JOIN daily_summaries s
			ON s.player_id = q.player_id AND s.summary_date = q.quest_date
		WHERE q.player_id = $1 AND q.id = $2
		FOR UPDATE OF q, s
	`, playerID, questID).Scan(
		&quest.ID,
		&quest.HabitID,
		&quest.HabitName,
		&quest.Difficulty,
		&questDate,
		&quest.CompletionXP,
		&quest.MissPenalty,
		&completedAt,
		&finalizedAt,
	)
	if err != nil {
		return life.Quest{}, false, normalizeError(err)
	}
	quest.Date = questDate.Format(time.DateOnly)
	quest.Completed = completedAt.Valid
	if completedAt.Valid {
		quest.CompletedAt = &completedAt.Time
	}
	quest.Finalized = finalizedAt.Valid
	return quest, finalizedAt.Valid, nil
}

func (r *Repository) quest(ctx context.Context, playerID, questID int64) (life.Quest, error) {
	var quest life.Quest
	var questDate time.Time
	var completedAt, finalizedAt sql.NullTime
	err := r.db.QueryRowContext(ctx, `
		SELECT q.id, q.habit_id, h.name, h.difficulty, q.quest_date,
			q.completion_xp, q.miss_penalty, q.completed_at, s.finalized_at
		FROM daily_quests q
		JOIN habits h ON h.id = q.habit_id
		JOIN daily_summaries s
			ON s.player_id = q.player_id AND s.summary_date = q.quest_date
		WHERE q.player_id = $1 AND q.id = $2
	`, playerID, questID).Scan(
		&quest.ID,
		&quest.HabitID,
		&quest.HabitName,
		&quest.Difficulty,
		&questDate,
		&quest.CompletionXP,
		&quest.MissPenalty,
		&completedAt,
		&finalizedAt,
	)
	if err != nil {
		return life.Quest{}, normalizeError(err)
	}
	quest.Date = questDate.Format(time.DateOnly)
	quest.Completed = completedAt.Valid
	if completedAt.Valid {
		quest.CompletedAt = &completedAt.Time
	}
	quest.Finalized = finalizedAt.Valid
	return quest, nil
}

type scanner interface {
	Scan(...any) error
}

func scanQuest(row scanner) (life.Quest, error) {
	var quest life.Quest
	var questDate time.Time
	var completedAt, finalizedAt sql.NullTime
	if err := row.Scan(
		&quest.ID,
		&quest.HabitID,
		&quest.HabitName,
		&quest.Difficulty,
		&questDate,
		&quest.CompletionXP,
		&quest.MissPenalty,
		&completedAt,
		&finalizedAt,
	); err != nil {
		return life.Quest{}, err
	}
	quest.Date = questDate.Format(time.DateOnly)
	quest.Completed = completedAt.Valid
	if completedAt.Valid {
		quest.CompletedAt = &completedAt.Time
	}
	quest.Finalized = finalizedAt.Valid
	return quest, nil
}

func requireOneRow(result sql.Result) error {
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return life.ErrNotFound
	}
	return nil
}

func normalizeError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return life.ErrNotFound
	}
	var pgError *pgconn.PgError
	if errors.As(err, &pgError) {
		switch pgError.Code {
		case "23505":
			return fmt.Errorf("%w: %s", life.ErrConflict, strings.TrimSpace(pgError.ConstraintName))
		case "23503", "23514":
			return fmt.Errorf("%w: %s", life.ErrInvalidInput, strings.TrimSpace(pgError.Message))
		}
	}
	if strings.Contains(err.Error(), "invalid input syntax for type date") {
		return fmt.Errorf("%w: date must use YYYY-MM-DD", life.ErrInvalidInput)
	}
	return err
}
