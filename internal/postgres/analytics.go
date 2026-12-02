package postgres

import (
	"context"
	"time"

	"lifeos/internal/life"
)

func (r *Repository) DailyAnalytics(
	ctx context.Context,
	playerID int64,
	from, to string,
) ([]life.DailyAnalytics, error) {
	rows, err := r.db.QueryContext(ctx, `
		WITH calendar AS (
			SELECT generate_series($2::date, $3::date, interval '1 day')::date AS report_date
		),
		ledger AS (
			SELECT (x.created_at AT TIME ZONE p.timezone)::date AS local_date,
				COALESCE(SUM(
					CASE
						WHEN x.transaction_type IN ('QUEST_COMPLETION', 'STREAK_REWARD')
							THEN x.amount
						WHEN x.transaction_type = 'ADMIN_ADJUSTMENT' AND x.amount > 0
							THEN x.amount
						WHEN x.transaction_type = 'CORRECTION_ADJUSTMENT'
							AND qc.id IS NOT NULL THEN qc.completion_xp_delta
						WHEN x.transaction_type = 'CORRECTION_ADJUSTMENT'
							AND (sra.id IS NOT NULL OR x.quest_id IS NOT NULL)
							THEN x.amount
						ELSE 0
					END
				), 0)::bigint AS earned_xp,
				COALESCE(SUM(
					CASE
						WHEN x.transaction_type = 'QUEST_PENALTY' THEN -x.amount
						WHEN x.transaction_type = 'ADMIN_ADJUSTMENT' AND x.amount < 0
							THEN -x.amount
						WHEN x.transaction_type = 'CORRECTION_ADJUSTMENT'
							AND qc.id IS NOT NULL THEN -qc.penalty_xp_delta
						ELSE 0
					END
				), 0)::bigint AS lost_xp,
				COALESCE(SUM(x.amount), 0)::bigint AS xp_delta
			FROM xp_transactions x
			JOIN players p ON p.id = x.player_id
			LEFT JOIN quest_corrections qc ON qc.xp_transaction_id = x.id
			LEFT JOIN streak_reward_adjustments sra ON sra.xp_transaction_id = x.id
			WHERE p.id = $1
				AND x.created_at >= ($2::date::timestamp AT TIME ZONE p.timezone)
				AND x.created_at < (($3::date + 1)::timestamp AT TIME ZONE p.timezone)
			GROUP BY local_date
		)
		SELECT c.report_date,
			COALESCE(s.scheduled_count, 0),
			COALESCE(s.completed_count, 0),
			COALESCE(s.missed_count, 0),
			COALESCE(s.completion_rate, 0)::double precision,
			COALESCE(s.earned_xp, 0),
			COALESCE(s.applied_penalty_xp, 0),
			COALESCE(s.net_xp, 0),
			COALESCE(l.earned_xp, 0),
			COALESCE(l.lost_xp, 0),
			COALESCE(l.xp_delta, 0)
		FROM calendar c
		LEFT JOIN daily_summaries s
			ON s.player_id = $1 AND s.summary_date = c.report_date
		LEFT JOIN ledger l ON l.local_date = c.report_date
		ORDER BY c.report_date
	`, playerID, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	days := make([]life.DailyAnalytics, 0)
	for rows.Next() {
		var day life.DailyAnalytics
		var date time.Time
		if err := rows.Scan(
			&date,
			&day.ScheduledQuests,
			&day.CompletedQuests,
			&day.MissedQuests,
			&day.CompletionRate,
			&day.QuestEarnedXP,
			&day.AppliedPenaltyXP,
			&day.DailyNetXP,
			&day.EarnedXP,
			&day.LostXP,
			&day.XPDelta,
		); err != nil {
			return nil, err
		}
		day.Date = date.Format(time.DateOnly)
		days = append(days, day)
	}
	return days, rows.Err()
}

func (r *Repository) HabitAnalytics(
	ctx context.Context,
	playerID int64,
	from, to string,
) ([]life.HabitAnalytics, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT h.id, h.name, h.difficulty,
			COUNT(q.id)::integer,
			COUNT(q.id) FILTER (WHERE q.completed_at IS NOT NULL)::integer,
			COUNT(q.id) FILTER (
				WHERE s.finalized_at IS NOT NULL AND q.completed_at IS NULL
			)::integer,
			CASE
				WHEN COUNT(q.id) = 0 THEN 0
				ELSE round(
					COUNT(q.id) FILTER (WHERE q.completed_at IS NOT NULL) * 100.0
					/ COUNT(q.id), 2
				)
			END::double precision,
			COALESCE(SUM(q.completion_xp) FILTER (WHERE q.completed_at IS NOT NULL), 0)::bigint,
			COALESCE(SUM(q.miss_penalty) FILTER (
				WHERE s.finalized_at IS NOT NULL AND q.completed_at IS NULL
			), 0)::bigint,
			COALESCE(st.current_streak, 0),
			COALESCE(st.best_streak, 0)
		FROM habits h
		LEFT JOIN daily_quests q
			ON q.habit_id = h.id
				AND q.player_id = h.player_id
				AND q.quest_date BETWEEN $2::date AND $3::date
		LEFT JOIN daily_summaries s
			ON s.player_id = q.player_id AND s.summary_date = q.quest_date
		LEFT JOIN habit_streaks st
			ON st.habit_id = h.id AND st.player_id = h.player_id
		WHERE h.player_id = $1
		GROUP BY h.id, h.name, h.difficulty, st.current_streak, st.best_streak
		ORDER BY h.id
	`, playerID, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	habits := make([]life.HabitAnalytics, 0)
	for rows.Next() {
		var habit life.HabitAnalytics
		if err := rows.Scan(
			&habit.HabitID,
			&habit.HabitName,
			&habit.Difficulty,
			&habit.ScheduledQuests,
			&habit.CompletedQuests,
			&habit.MissedQuests,
			&habit.CompletionRate,
			&habit.EarnedXP,
			&habit.AppliedPenaltyXP,
			&habit.CurrentStreak,
			&habit.BestStreak,
		); err != nil {
			return nil, err
		}
		habits = append(habits, habit)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(habits) == 0 {
		return []life.HabitAnalytics{}, nil
	}
	return habits, nil
}
