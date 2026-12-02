package life

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

type Repository interface {
	PlayerForUser(context.Context, int64) (Player, error)
	ProfileData(context.Context, int64) (ProfileData, error)
	ListHabits(context.Context, int64) ([]Habit, error)
	CreateHabit(context.Context, int64, HabitChanges) (Habit, error)
	UpdateHabit(context.Context, int64, int64, HabitChanges) (Habit, error)
	SetHabitActive(context.Context, int64, int64, bool) (Habit, error)
	EnsureQuests(context.Context, int64, time.Time) error
	ListQuests(context.Context, int64, time.Time) ([]Quest, error)
	DailySummary(context.Context, int64, time.Time) (DailySummary, error)
	CompleteQuest(context.Context, int64, int64, string) (Quest, error)
	SetQuestIncomplete(context.Context, int64, int64, string) (Quest, error)
	FinalizeDay(context.Context, int64, time.Time) (DailySummary, error)
	CorrectQuest(context.Context, int64, int64, string, string, bool, string) (QuestCorrectionResult, error)
	ListQuestCorrections(context.Context, int64, int64) ([]QuestCorrection, error)
	StreakData(context.Context, int64) ([]StreakData, error)
	StreakInstances(context.Context, int64) ([]StreakInstance, error)
	ClaimedMilestones(context.Context, int64) ([]ClaimedMilestone, error)
	StreakMilestoneConfiguration(context.Context) (StreakMilestoneConfiguration, error)
	ClaimStreakReward(context.Context, int64, int64, int) (StreakRewardClaim, error)
	DailyAnalytics(context.Context, int64, string, string) ([]DailyAnalytics, error)
	HabitAnalytics(context.Context, int64, string, string) ([]HabitAnalytics, error)
	ListXPTransactions(context.Context, int64, int, int64) ([]XPTransaction, error)
}

type Service struct {
	repository Repository
	now        func() time.Time
}

func NewService(repository Repository) *Service {
	return &Service{repository: repository, now: time.Now}
}

func (s *Service) Profile(ctx context.Context) (PlayerProfile, error) {
	player, err := s.player(ctx)
	if err != nil {
		return PlayerProfile{}, err
	}
	data, err := s.repository.ProfileData(ctx, player.ID)
	if err != nil {
		return PlayerProfile{}, err
	}
	return BuildPlayerProfile(data.Player, data.LifetimeXP, data.Levels), nil
}

func BuildPlayerProfile(player Player, lifetimeXP int64, levels []Level) PlayerProfile {
	profile := PlayerProfile{
		PlayerName: player.DisplayName,
		Timezone:   player.Timezone,
		LifetimeXP: lifetimeXP,
	}
	if len(levels) == 0 {
		return profile
	}

	slices.SortFunc(levels, func(a, b Level) int {
		return cmp.Compare(a.RequiredXP, b.RequiredXP)
	})
	levelIndex := 0
	for index := range levels {
		if levels[index].RequiredXP <= lifetimeXP {
			levelIndex = index
		} else {
			break
		}
	}
	current := levels[levelIndex]
	profile.CurrentLevel = current.Number
	profile.CurrentRank = current.Rank

	if levelIndex == len(levels)-1 {
		profile.AtMaximumConfigured = true
		return profile
	}

	next := levels[levelIndex+1]
	xpRemaining := next.RequiredXP - lifetimeXP
	progress := float64(lifetimeXP-current.RequiredXP) /
		float64(next.RequiredXP-current.RequiredXP) * 100
	progress = math.Max(0, math.Min(100, progress))

	profile.NextLevel = intPointer(next.Number)
	profile.NextLevelXP = int64Pointer(next.RequiredXP)
	profile.XPToNextLevel = int64Pointer(xpRemaining)
	profile.LevelProgress = float64Pointer(math.Round(progress*100) / 100)
	return profile
}

func (s *Service) Habits(ctx context.Context) ([]Habit, error) {
	player, err := s.player(ctx)
	if err != nil {
		return nil, err
	}
	return s.repository.ListHabits(ctx, player.ID)
}

func (s *Service) CreateHabit(ctx context.Context, input HabitInput) (Habit, error) {
	changes, err := s.validateHabitInput(ctx, input)
	if err != nil {
		return Habit{}, err
	}
	player, err := s.player(ctx)
	if err != nil {
		return Habit{}, err
	}
	return s.repository.CreateHabit(ctx, player.ID, changes)
}

func (s *Service) UpdateHabit(ctx context.Context, id int64, input HabitInput) (Habit, error) {
	if id <= 0 {
		return Habit{}, fmt.Errorf("%w: habit id must be positive", ErrInvalidInput)
	}
	changes, err := s.validateHabitInput(ctx, input)
	if err != nil {
		return Habit{}, err
	}
	player, err := s.player(ctx)
	if err != nil {
		return Habit{}, err
	}
	return s.repository.UpdateHabit(ctx, player.ID, id, changes)
}

func (s *Service) SetHabitActive(ctx context.Context, id int64, active bool) (Habit, error) {
	if id <= 0 {
		return Habit{}, fmt.Errorf("%w: habit id must be positive", ErrInvalidInput)
	}
	player, err := s.player(ctx)
	if err != nil {
		return Habit{}, err
	}
	return s.repository.SetHabitActive(ctx, player.ID, id, active)
}

func (s *Service) Quests(ctx context.Context, date string) ([]Quest, error) {
	player, err := s.player(ctx)
	if err != nil {
		return nil, err
	}
	questDate, err := s.parseDate(player, date)
	if err != nil {
		return nil, err
	}
	if err := s.repository.EnsureQuests(ctx, player.ID, questDate); err != nil {
		return nil, err
	}
	return s.repository.ListQuests(ctx, player.ID, questDate)
}

func (s *Service) Summary(ctx context.Context, date string) (DailySummary, error) {
	player, err := s.player(ctx)
	if err != nil {
		return DailySummary{}, err
	}
	summaryDate, err := s.parseDate(player, date)
	if err != nil {
		return DailySummary{}, err
	}
	if err := s.repository.EnsureQuests(ctx, player.ID, summaryDate); err != nil {
		return DailySummary{}, err
	}
	return s.repository.DailySummary(ctx, player.ID, summaryDate)
}

func (s *Service) CompleteQuest(ctx context.Context, id int64) (Quest, error) {
	if id <= 0 {
		return Quest{}, fmt.Errorf("%w: quest id must be positive", ErrInvalidInput)
	}
	player, err := s.player(ctx)
	if err != nil {
		return Quest{}, err
	}
	today, err := s.localToday(player)
	if err != nil {
		return Quest{}, err
	}
	return s.repository.CompleteQuest(ctx, player.ID, id, today.Format(time.DateOnly))
}

func (s *Service) SetQuestIncomplete(ctx context.Context, id int64) (Quest, error) {
	if id <= 0 {
		return Quest{}, fmt.Errorf("%w: quest id must be positive", ErrInvalidInput)
	}
	player, err := s.player(ctx)
	if err != nil {
		return Quest{}, err
	}
	today, err := s.localToday(player)
	if err != nil {
		return Quest{}, err
	}
	return s.repository.SetQuestIncomplete(ctx, player.ID, id, today.Format(time.DateOnly))
}

func (s *Service) FinalizeDay(ctx context.Context, date string, confirmed bool) (DailySummary, error) {
	if !confirmed {
		return DailySummary{}, fmt.Errorf("%w: explicit confirmation is required", ErrInvalidInput)
	}
	player, err := s.player(ctx)
	if err != nil {
		return DailySummary{}, err
	}
	finalizeDate, err := s.parseDate(player, date)
	if err != nil {
		return DailySummary{}, err
	}
	today, err := s.localDate(player)
	if err != nil {
		return DailySummary{}, err
	}
	if !finalizeDate.Before(today) {
		return DailySummary{}, ErrFinalizeDate
	}
	if err := s.repository.EnsureQuests(ctx, player.ID, finalizeDate); err != nil {
		return DailySummary{}, err
	}
	return s.repository.FinalizeDay(ctx, player.ID, finalizeDate)
}

func (s *Service) CorrectQuest(ctx context.Context, id int64, completed bool, reason string) (QuestCorrectionResult, error) {
	if id <= 0 {
		return QuestCorrectionResult{}, fmt.Errorf("%w: quest id must be positive", ErrInvalidInput)
	}
	reason = strings.TrimSpace(reason)
	if reason == "" || len([]rune(reason)) > 500 {
		return QuestCorrectionResult{}, fmt.Errorf("%w: reason must contain 1 to 500 characters", ErrInvalidInput)
	}
	player, err := s.player(ctx)
	if err != nil {
		return QuestCorrectionResult{}, err
	}
	today, err := s.localDate(player)
	if err != nil {
		return QuestCorrectionResult{}, err
	}
	earliest := today.AddDate(0, 0, -2)
	return s.repository.CorrectQuest(
		ctx,
		player.ID,
		id,
		earliest.Format(time.DateOnly),
		today.Format(time.DateOnly),
		completed,
		reason,
	)
}

func (s *Service) QuestCorrections(ctx context.Context, id int64) ([]QuestCorrection, error) {
	if id <= 0 {
		return nil, fmt.Errorf("%w: quest id must be positive", ErrInvalidInput)
	}
	player, err := s.player(ctx)
	if err != nil {
		return nil, err
	}
	return s.repository.ListQuestCorrections(ctx, player.ID, id)
}

func (s *Service) Streaks(ctx context.Context) ([]Streak, error) {
	player, err := s.player(ctx)
	if err != nil {
		return nil, err
	}
	streakData, err := s.repository.StreakData(ctx, player.ID)
	if err != nil {
		return nil, err
	}
	configuration, err := s.repository.StreakMilestoneConfiguration(ctx)
	if err != nil {
		return nil, err
	}
	streaks := make([]Streak, 0, len(streakData))
	for _, data := range streakData {
		streak := Streak{
			HabitID:                 data.HabitID,
			HabitName:               data.HabitName,
			CurrentStreak:           data.CurrentStreak,
			BestStreak:              data.BestStreak,
			CurrentStreakInstanceID: data.CurrentStreakInstanceID,
		}
		if days, reward, progress, ok := configuration.Progress(data.CurrentStreak); ok {
			streak.NextMilestoneDays = intPointer(days)
			streak.NextMilestoneRewardXP = int64Pointer(reward)
			streak.ProgressToNextMilestone = float64Pointer(progress)
		}
		streaks = append(streaks, streak)
	}
	return streaks, nil
}

func (s *Service) Streak(ctx context.Context, habitID int64) (Streak, error) {
	if habitID <= 0 {
		return Streak{}, fmt.Errorf("%w: habit id must be positive", ErrInvalidInput)
	}
	streaks, err := s.Streaks(ctx)
	if err != nil {
		return Streak{}, err
	}
	for _, streak := range streaks {
		if streak.HabitID == habitID {
			return streak, nil
		}
	}
	return Streak{}, ErrNotFound
}

func (s *Service) StreakRewards(ctx context.Context) ([]StreakReward, error) {
	player, err := s.player(ctx)
	if err != nil {
		return nil, err
	}
	instances, err := s.repository.StreakInstances(ctx, player.ID)
	if err != nil {
		return nil, err
	}
	claimed, err := s.repository.ClaimedMilestones(ctx, player.ID)
	if err != nil {
		return nil, err
	}
	claimedSet := make(map[string]struct{}, len(claimed))
	for _, claim := range claimed {
		claimedSet[streakRewardID(claim.StreakInstanceID, claim.MilestoneDays)] = struct{}{}
	}
	configuration, err := s.repository.StreakMilestoneConfiguration(ctx)
	if err != nil {
		return nil, err
	}

	rewards := make([]StreakReward, 0)
	for _, instance := range instances {
		for _, milestone := range configuration.MilestonesThrough(instance.Length) {
			id := streakRewardID(instance.ID, milestone.Days)
			if _, alreadyClaimed := claimedSet[id]; alreadyClaimed {
				continue
			}
			rewards = append(rewards, StreakReward{
				ID:               id,
				HabitID:          instance.HabitID,
				HabitName:        instance.HabitName,
				StreakInstanceID: instance.ID,
				StreakStartDate:  instance.StartDate,
				StreakLength:     instance.Length,
				MilestoneDays:    milestone.Days,
				RewardXP:         milestone.RewardXP,
			})
		}
	}
	slices.SortFunc(rewards, func(a, b StreakReward) int {
		if order := cmp.Compare(a.StreakStartDate, b.StreakStartDate); order != 0 {
			return order
		}
		if order := cmp.Compare(a.HabitID, b.HabitID); order != 0 {
			return order
		}
		return cmp.Compare(a.MilestoneDays, b.MilestoneDays)
	})
	return rewards, nil
}

func (s *Service) ClaimStreakReward(ctx context.Context, rewardID string) (StreakRewardClaim, error) {
	instanceID, milestoneDays, err := parseStreakRewardID(rewardID)
	if err != nil {
		return StreakRewardClaim{}, err
	}
	player, err := s.player(ctx)
	if err != nil {
		return StreakRewardClaim{}, err
	}
	return s.repository.ClaimStreakReward(ctx, player.ID, instanceID, milestoneDays)
}

func (s *Service) DailyAnalytics(ctx context.Context, from, to string) ([]DailyAnalytics, error) {
	player, startDate, endDate, err := s.analyticsRange(ctx, from, to)
	if err != nil {
		return nil, err
	}
	return s.repository.DailyAnalytics(
		ctx, player.ID, startDate.Format(time.DateOnly), endDate.Format(time.DateOnly),
	)
}

func (s *Service) WeeklyAnalytics(ctx context.Context, from, to string) ([]PeriodAnalytics, error) {
	daily, err := s.DailyAnalytics(ctx, from, to)
	if err != nil {
		return nil, err
	}
	return aggregateAnalytics(daily, from, to, analyticsWeek)
}

func (s *Service) MonthlyAnalytics(ctx context.Context, from, to string) ([]PeriodAnalytics, error) {
	daily, err := s.DailyAnalytics(ctx, from, to)
	if err != nil {
		return nil, err
	}
	return aggregateAnalytics(daily, from, to, analyticsMonth)
}

func (s *Service) HabitAnalytics(ctx context.Context, from, to string) ([]HabitAnalytics, error) {
	player, startDate, endDate, err := s.analyticsRange(ctx, from, to)
	if err != nil {
		return nil, err
	}
	return s.repository.HabitAnalytics(
		ctx, player.ID, startDate.Format(time.DateOnly), endDate.Format(time.DateOnly),
	)
}

func (s *Service) analyticsRange(
	ctx context.Context,
	from, to string,
) (Player, time.Time, time.Time, error) {
	if from == "" || to == "" {
		return Player{}, time.Time{}, time.Time{},
			fmt.Errorf("%w: from and to dates are required", ErrInvalidInput)
	}
	player, err := s.player(ctx)
	if err != nil {
		return Player{}, time.Time{}, time.Time{}, err
	}
	startDate, err := s.parseDate(player, from)
	if err != nil {
		return Player{}, time.Time{}, time.Time{}, err
	}
	endDate, err := s.parseDate(player, to)
	if err != nil {
		return Player{}, time.Time{}, time.Time{}, err
	}
	today, err := s.localDate(player)
	if err != nil {
		return Player{}, time.Time{}, time.Time{}, err
	}
	if startDate.After(endDate) {
		return Player{}, time.Time{}, time.Time{},
			fmt.Errorf("%w: from date must not be after to date", ErrInvalidInput)
	}
	if endDate.After(today) {
		return Player{}, time.Time{}, time.Time{},
			fmt.Errorf("%w: analytics cannot include future dates", ErrInvalidInput)
	}
	startUTC := time.Date(startDate.Year(), startDate.Month(), startDate.Day(), 0, 0, 0, 0, time.UTC)
	endUTC := time.Date(endDate.Year(), endDate.Month(), endDate.Day(), 0, 0, 0, 0, time.UTC)
	if endUTC.Sub(startUTC)/(24*time.Hour) >= 366 {
		return Player{}, time.Time{}, time.Time{},
			fmt.Errorf("%w: analytics range cannot exceed 366 calendar days", ErrInvalidInput)
	}
	return player, startDate, endDate, nil
}

func (s *Service) XPTransactions(ctx context.Context, limit int, beforeID int64) ([]XPTransaction, error) {
	if limit == 0 {
		limit = 50
	}
	if limit < 1 || limit > 100 {
		return nil, fmt.Errorf("%w: limit must be between 1 and 100", ErrInvalidInput)
	}
	if beforeID < 0 {
		return nil, fmt.Errorf("%w: before_id cannot be negative", ErrInvalidInput)
	}
	player, err := s.player(ctx)
	if err != nil {
		return nil, err
	}
	return s.repository.ListXPTransactions(ctx, player.ID, limit, beforeID)
}

func (s *Service) validateHabitInput(ctx context.Context, input HabitInput) (HabitChanges, error) {
	name := strings.TrimSpace(input.Name)
	if name == "" {
		return HabitChanges{}, fmt.Errorf("%w: habit name is required", ErrInvalidInput)
	}
	if input.Difficulty != "Easy" && input.Difficulty != "Medium" && input.Difficulty != "Hard" {
		return HabitChanges{}, fmt.Errorf("%w: difficulty must be Easy, Medium, or Hard", ErrInvalidInput)
	}
	if input.CompletionXP < 0 || input.MissPenalty < 0 {
		return HabitChanges{}, fmt.Errorf("%w: XP and penalty values cannot be negative", ErrInvalidInput)
	}
	if len(input.ActiveDays) == 0 {
		return HabitChanges{}, fmt.Errorf("%w: at least one active weekday is required", ErrInvalidInput)
	}
	days := append([]int(nil), input.ActiveDays...)
	slices.Sort(days)
	for index, day := range days {
		if day < 1 || day > 7 || (index > 0 && days[index-1] == day) {
			return HabitChanges{}, fmt.Errorf("%w: active weekdays must be unique ISO weekdays from 1 to 7", ErrInvalidInput)
		}
	}

	player, err := s.player(ctx)
	if err != nil {
		return HabitChanges{}, err
	}
	location, err := time.LoadLocation(player.Timezone)
	if err != nil {
		return HabitChanges{}, fmt.Errorf("load player timezone %q: %w", player.Timezone, err)
	}
	startDate := s.now().In(location)
	if input.StartDate != "" {
		startDate, err = time.ParseInLocation(time.DateOnly, input.StartDate, location)
		if err != nil {
			return HabitChanges{}, fmt.Errorf("%w: start_date must use YYYY-MM-DD", ErrInvalidInput)
		}
	}

	return HabitChanges{
		Name:         name,
		Difficulty:   input.Difficulty,
		CompletionXP: input.CompletionXP,
		MissPenalty:  input.MissPenalty,
		ActiveDays:   days,
		StartDate:    startDate,
	}, nil
}

type accountIDContextKey struct{}

func WithAccountID(ctx context.Context, accountID int64) context.Context {
	return context.WithValue(ctx, accountIDContextKey{}, accountID)
}

func (s *Service) player(ctx context.Context) (Player, error) {
	accountID, ok := ctx.Value(accountIDContextKey{}).(int64)
	if !ok || accountID < 1 {
		return Player{}, ErrAccountRequired
	}
	return s.repository.PlayerForUser(ctx, accountID)
}

func (s *Service) parseDate(player Player, value string) (time.Time, error) {
	if value == "" {
		return s.localToday(player)
	}
	location, err := time.LoadLocation(player.Timezone)
	if err != nil {
		return time.Time{}, fmt.Errorf("load player timezone %q: %w", player.Timezone, err)
	}
	date, err := time.ParseInLocation(time.DateOnly, value, location)
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: date must use YYYY-MM-DD", ErrInvalidInput)
	}
	return date, nil
}

func (s *Service) localToday(player Player) (time.Time, error) {
	location, err := time.LoadLocation(player.Timezone)
	if err != nil {
		return time.Time{}, fmt.Errorf("load player timezone %q: %w", player.Timezone, err)
	}
	return s.now().In(location), nil
}

func (s *Service) localDate(player Player) (time.Time, error) {
	now, err := s.localToday(player)
	if err != nil {
		return time.Time{}, err
	}
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()), nil
}

func intPointer(value int) *int       { return &value }
func int64Pointer(value int64) *int64 { return &value }
func float64Pointer(value float64) *float64 {
	return &value
}

func streakRewardID(instanceID int64, milestoneDays int) string {
	return fmt.Sprintf("%d:%d", instanceID, milestoneDays)
}

func parseStreakRewardID(value string) (int64, int, error) {
	instanceValue, milestoneValue, ok := strings.Cut(value, ":")
	if !ok {
		return 0, 0, fmt.Errorf("%w: malformed streak reward id", ErrInvalidInput)
	}
	instanceID, instanceErr := strconv.ParseInt(instanceValue, 10, 64)
	milestoneDays, milestoneErr := strconv.Atoi(milestoneValue)
	if instanceErr != nil || milestoneErr != nil || instanceID < 1 || milestoneDays < 1 {
		return 0, 0, fmt.Errorf("%w: malformed streak reward id", ErrInvalidInput)
	}
	return instanceID, milestoneDays, nil
}
