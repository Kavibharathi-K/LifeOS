package life

import (
	"testing"
)

func TestBuildPlayerProfileProgression(t *testing.T) {
	player := Player{DisplayName: "Tester", Timezone: "Asia/Kolkata"}
	levels := []Level{
		{Number: 1, RequiredXP: 0, Rank: "Beginner"},
		{Number: 2, RequiredXP: 300, Rank: "Apprentice"},
		{Number: 3, RequiredXP: 750, Rank: "Disciplined"},
		{Number: 4, RequiredXP: 1500, Rank: "Consistent"},
	}

	tests := []struct {
		name      string
		xp        int64
		level     int
		rank      string
		remaining int64
		progress  float64
		atMaximum bool
		nextLevel *int
	}{
		{name: "level one", xp: 0, level: 1, rank: "Beginner", remaining: 300, progress: 0, nextLevel: intPointer(2)},
		{name: "one below threshold", xp: 299, level: 1, rank: "Beginner", remaining: 1, progress: 99.67, nextLevel: intPointer(2)},
		{name: "exact threshold", xp: 300, level: 2, rank: "Apprentice", remaining: 450, progress: 0, nextLevel: intPointer(3)},
		{name: "middle of level", xp: 1250, level: 3, rank: "Disciplined", remaining: 250, progress: 66.67, nextLevel: intPointer(4)},
		{name: "last configured level", xp: 1500, level: 4, rank: "Consistent", atMaximum: true},
		{name: "above configured levels", xp: 4000, level: 4, rank: "Consistent", atMaximum: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			profile := BuildPlayerProfile(player, test.xp, append([]Level(nil), levels...))
			if profile.Timezone != player.Timezone {
				t.Fatalf("profile timezone = %q, want %q", profile.Timezone, player.Timezone)
			}
			if profile.CurrentLevel != test.level || profile.CurrentRank != test.rank {
				t.Fatalf("profile level/rank = %d/%q, want %d/%q",
					profile.CurrentLevel, profile.CurrentRank, test.level, test.rank)
			}
			if profile.AtMaximumConfigured != test.atMaximum {
				t.Fatalf("at maximum = %v, want %v", profile.AtMaximumConfigured, test.atMaximum)
			}
			if test.nextLevel == nil {
				if profile.NextLevel != nil || profile.XPToNextLevel != nil || profile.LevelProgress != nil {
					t.Fatalf("maximum profile should not advertise an unconfigured next level: %+v", profile)
				}
				return
			}
			if profile.NextLevel == nil || *profile.NextLevel != *test.nextLevel {
				t.Fatalf("next level = %v, want %d", profile.NextLevel, *test.nextLevel)
			}
			if profile.XPToNextLevel == nil || *profile.XPToNextLevel != test.remaining {
				t.Fatalf("XP remaining = %v, want %d", profile.XPToNextLevel, test.remaining)
			}
			if profile.LevelProgress == nil || *profile.LevelProgress != test.progress {
				t.Fatalf("progress = %v, want %.2f", profile.LevelProgress, test.progress)
			}
		})
	}
}

func TestStreakMilestoneConfiguration(t *testing.T) {
	configuration := StreakMilestoneConfiguration{
		Milestones: []StreakMilestone{
			{Days: 3, RewardXP: 10},
			{Days: 5, RewardXP: 15},
			{Days: 7, RewardXP: 25},
		},
		Extensions: []StreakMilestoneExtension{
			{FirstDays: 10, StepDays: 5, FirstRewardXP: 40, RewardIncrement: 20},
		},
	}

	for _, test := range []struct {
		days     int
		wantXP   int64
		wantOkay bool
	}{
		{days: 3, wantXP: 10, wantOkay: true},
		{days: 8},
		{days: 10, wantXP: 40, wantOkay: true},
		{days: 15, wantXP: 60, wantOkay: true},
	} {
		gotXP, ok := configuration.RewardFor(test.days)
		if gotXP != test.wantXP || ok != test.wantOkay {
			t.Errorf("RewardFor(%d) = %d, %v; want %d, %v",
				test.days, gotXP, ok, test.wantXP, test.wantOkay)
		}
	}

	tests := []struct {
		current   int
		next      int
		reward    int64
		progress  float64
		wantFound bool
	}{
		{current: 0, next: 3, reward: 10, progress: 0, wantFound: true},
		{current: 3, next: 5, reward: 15, progress: 0, wantFound: true},
		{current: 4, next: 5, reward: 15, progress: 50, wantFound: true},
		{current: 8, next: 10, reward: 40, progress: 33.33, wantFound: true},
	}
	for _, test := range tests {
		next, reward, progress, ok := configuration.Progress(test.current)
		if next != test.next || reward != test.reward || progress != test.progress || ok != test.wantFound {
			t.Errorf("Progress(%d) = %d, %d, %.2f, %v; want %d, %d, %.2f, %v",
				test.current, next, reward, progress, ok,
				test.next, test.reward, test.progress, test.wantFound)
		}
	}

	milestones := configuration.MilestonesThrough(16)
	if len(milestones) != 5 || milestones[4] != (StreakMilestone{Days: 15, RewardXP: 60}) {
		t.Errorf("MilestonesThrough(16) = %+v; want milestones through day 15", milestones)
	}
}

func TestAggregateAnalyticsUsesCalendarBoundariesAndWeightedRates(t *testing.T) {
	daily := []DailyAnalytics{
		{Date: "2026-11-29", ScheduledQuests: 2, CompletedQuests: 1, CompletionRate: 50, EarnedXP: 8, XPDelta: 6},
		{Date: "2026-11-30", ScheduledQuests: 3, CompletedQuests: 3, CompletionRate: 100, EarnedXP: 20, XPDelta: 20},
		{Date: "2026-12-01", ScheduledQuests: 1, CompletedQuests: 0, CompletionRate: 0, MissedQuests: 1, LostXP: 4, XPDelta: -4},
	}

	weekly, err := aggregateAnalytics(daily, "2026-11-29", "2026-12-01", analyticsWeek)
	if err != nil {
		t.Fatal(err)
	}
	if len(weekly) != 2 || weekly[0].PeriodStart != "2026-11-29" ||
		weekly[0].PeriodEnd != "2026-11-29" || weekly[0].CompletionRate != 50 ||
		weekly[1].PeriodStart != "2026-11-30" || weekly[1].PeriodEnd != "2026-12-01" ||
		weekly[1].CompletionRate != 75 {
		t.Fatalf("weekly analytics = %+v", weekly)
	}

	monthly, err := aggregateAnalytics(daily, "2026-11-29", "2026-12-01", analyticsMonth)
	if err != nil {
		t.Fatal(err)
	}
	if len(monthly) != 2 || monthly[0].PeriodStart != "2026-11-29" ||
		monthly[0].PeriodEnd != "2026-11-30" || monthly[0].CompletionRate != 80 ||
		monthly[0].EarnedXP != 28 || monthly[1].PeriodStart != "2026-12-01" ||
		monthly[1].PeriodEnd != "2026-12-01" || monthly[1].XPDelta != -4 {
		t.Fatalf("monthly analytics = %+v", monthly)
	}
}
