package life

import "time"

type Player struct {
	ID          int64  `json:"id"`
	DisplayName string `json:"display_name"`
	Timezone    string `json:"timezone"`
}

type PlayerProfile struct {
	PlayerName          string   `json:"player_name"`
	Timezone            string   `json:"timezone"`
	LifetimeXP          int64    `json:"lifetime_xp"`
	CurrentLevel        int      `json:"current_level"`
	CurrentRank         string   `json:"current_rank"`
	NextLevel           *int     `json:"next_level,omitempty"`
	NextLevelXP         *int64   `json:"next_level_xp,omitempty"`
	XPToNextLevel       *int64   `json:"xp_to_next_level,omitempty"`
	LevelProgress       *float64 `json:"level_progress_percent,omitempty"`
	AtMaximumConfigured bool     `json:"at_maximum_configured_level"`
}

type Level struct {
	Number     int
	RequiredXP int64
	Rank       string
}

type Habit struct {
	ID           int64     `json:"id"`
	Name         string    `json:"name"`
	Difficulty   string    `json:"difficulty"`
	CompletionXP int       `json:"completion_xp"`
	MissPenalty  int       `json:"miss_penalty"`
	ActiveDays   []int     `json:"active_days"`
	Active       bool      `json:"active"`
	StartDate    string    `json:"start_date"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type HabitInput struct {
	Name         string `json:"name"`
	Difficulty   string `json:"difficulty"`
	CompletionXP int    `json:"completion_xp"`
	MissPenalty  int    `json:"miss_penalty"`
	ActiveDays   []int  `json:"active_days"`
	StartDate    string `json:"start_date,omitempty"`
}

type Quest struct {
	ID           int64      `json:"id"`
	HabitID      int64      `json:"habit_id"`
	HabitName    string     `json:"habit_name"`
	Difficulty   string     `json:"difficulty"`
	Date         string     `json:"date"`
	CompletionXP int        `json:"completion_xp"`
	MissPenalty  int        `json:"miss_penalty"`
	Completed    bool       `json:"completed"`
	CompletedAt  *time.Time `json:"completed_at,omitempty"`
	Finalized    bool       `json:"finalized"`
}

type DailySummary struct {
	Date             string     `json:"date"`
	ScheduledQuests  int        `json:"scheduled_quests"`
	CompletedQuests  int        `json:"completed_quests"`
	RemainingQuests  int        `json:"remaining_quests"`
	MissedQuests     int        `json:"missed_quests"`
	EarnedXP         int64      `json:"earned_xp"`
	PendingPenaltyXP int64      `json:"pending_penalty_xp"`
	AppliedPenaltyXP int64      `json:"applied_penalty_xp"`
	NetXP            int64      `json:"net_xp"`
	CompletionRate   float64    `json:"completion_rate"`
	Finalized        bool       `json:"finalized"`
	FinalizedAt      *time.Time `json:"finalized_at,omitempty"`
}

type DailyAnalytics struct {
	Date             string  `json:"date"`
	ScheduledQuests  int     `json:"scheduled_quests"`
	CompletedQuests  int     `json:"completed_quests"`
	MissedQuests     int     `json:"missed_quests"`
	CompletionRate   float64 `json:"completion_rate"`
	QuestEarnedXP    int64   `json:"quest_earned_xp"`
	AppliedPenaltyXP int64   `json:"applied_penalty_xp"`
	DailyNetXP       int64   `json:"daily_net_xp"`
	EarnedXP         int64   `json:"earned_xp"`
	LostXP           int64   `json:"lost_xp"`
	XPDelta          int64   `json:"xp_delta"`
}

type PeriodAnalytics struct {
	PeriodStart      string  `json:"period_start"`
	PeriodEnd        string  `json:"period_end"`
	ScheduledQuests  int     `json:"scheduled_quests"`
	CompletedQuests  int     `json:"completed_quests"`
	MissedQuests     int     `json:"missed_quests"`
	CompletionRate   float64 `json:"completion_rate"`
	QuestEarnedXP    int64   `json:"quest_earned_xp"`
	AppliedPenaltyXP int64   `json:"applied_penalty_xp"`
	DailyNetXP       int64   `json:"daily_net_xp"`
	EarnedXP         int64   `json:"earned_xp"`
	LostXP           int64   `json:"lost_xp"`
	XPDelta          int64   `json:"xp_delta"`
}

type HabitAnalytics struct {
	HabitID          int64   `json:"habit_id"`
	HabitName        string  `json:"habit_name"`
	Difficulty       string  `json:"difficulty"`
	ScheduledQuests  int     `json:"scheduled_quests"`
	CompletedQuests  int     `json:"completed_quests"`
	MissedQuests     int     `json:"missed_quests"`
	CompletionRate   float64 `json:"completion_rate"`
	EarnedXP         int64   `json:"earned_xp"`
	AppliedPenaltyXP int64   `json:"applied_penalty_xp"`
	CurrentStreak    int     `json:"current_streak"`
	BestStreak       int     `json:"best_streak"`
}

type QuestCorrection struct {
	ID                 int64     `json:"id"`
	QuestID            int64     `json:"quest_id"`
	OriginalCompleted  bool      `json:"original_completed"`
	CorrectedCompleted bool      `json:"corrected_completed"`
	Reason             string    `json:"reason"`
	CompletionXPDelta  int64     `json:"completion_xp_delta"`
	PenaltyXPDelta     int64     `json:"penalty_xp_delta"`
	XPDelta            int64     `json:"xp_delta"`
	XPTransactionID    *int64    `json:"xp_transaction_id,omitempty"`
	CreatedAt          time.Time `json:"created_at"`
}

type QuestCorrectionResult struct {
	Quest      Quest            `json:"quest"`
	Summary    DailySummary     `json:"summary"`
	Correction *QuestCorrection `json:"correction,omitempty"`
}

type Streak struct {
	HabitID                 int64    `json:"habit_id"`
	HabitName               string   `json:"habit_name"`
	CurrentStreak           int      `json:"current_streak"`
	BestStreak              int      `json:"best_streak"`
	CurrentStreakInstanceID *int64   `json:"current_streak_instance_id,omitempty"`
	NextMilestoneDays       *int     `json:"next_milestone_days,omitempty"`
	NextMilestoneRewardXP   *int64   `json:"next_milestone_reward_xp,omitempty"`
	ProgressToNextMilestone *float64 `json:"progress_to_next_milestone_percent,omitempty"`
}

type StreakData struct {
	HabitID                 int64
	HabitName               string
	CurrentStreak           int
	BestStreak              int
	CurrentStreakInstanceID *int64
}

type StreakInstance struct {
	ID        int64
	HabitID   int64
	HabitName string
	StartDate string
	Length    int
}

type ClaimedMilestone struct {
	StreakInstanceID int64
	MilestoneDays    int
}

type StreakMilestone struct {
	Days     int
	RewardXP int64
}

type StreakMilestoneExtension struct {
	FirstDays       int
	StepDays        int
	FirstRewardXP   int64
	RewardIncrement int64
}

type StreakMilestoneConfiguration struct {
	Milestones []StreakMilestone
	Extensions []StreakMilestoneExtension
}

type StreakReward struct {
	ID               string `json:"id"`
	HabitID          int64  `json:"habit_id"`
	HabitName        string `json:"habit_name"`
	StreakInstanceID int64  `json:"streak_instance_id"`
	StreakStartDate  string `json:"streak_start_date"`
	StreakLength     int    `json:"streak_length"`
	MilestoneDays    int    `json:"milestone_days"`
	RewardXP         int64  `json:"reward_xp"`
}

type StreakRewardClaim struct {
	ID               int64     `json:"id"`
	HabitID          int64     `json:"habit_id"`
	StreakInstanceID int64     `json:"streak_instance_id"`
	MilestoneDays    int       `json:"milestone_days"`
	RewardXP         int64     `json:"reward_xp"`
	XPTransactionID  int64     `json:"xp_transaction_id"`
	ClaimedAt        time.Time `json:"claimed_at"`
}

type XPTransaction struct {
	ID          int64     `json:"id"`
	Type        string    `json:"type"`
	Amount      int64     `json:"amount"`
	QuestID     *int64    `json:"quest_id,omitempty"`
	HabitID     *int64    `json:"habit_id,omitempty"`
	RelatedDate *string   `json:"related_date,omitempty"`
	Description string    `json:"description"`
	CreatedAt   time.Time `json:"created_at"`
}

type ProfileData struct {
	Player     Player
	LifetimeXP int64
	Levels     []Level
}

type HabitChanges struct {
	Name         string
	Difficulty   string
	CompletionXP int
	MissPenalty  int
	ActiveDays   []int
	StartDate    time.Time
}
