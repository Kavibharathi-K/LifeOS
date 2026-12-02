package life

import (
	"fmt"
	"time"
)

type analyticsGranularity uint8

const (
	analyticsWeek analyticsGranularity = iota
	analyticsMonth
)

func aggregateAnalytics(
	daily []DailyAnalytics,
	from, to string,
	granularity analyticsGranularity,
) ([]PeriodAnalytics, error) {
	rangeStart, err := time.Parse(time.DateOnly, from)
	if err != nil {
		return nil, fmt.Errorf("parse analytics start date: %w", err)
	}
	rangeEnd, err := time.Parse(time.DateOnly, to)
	if err != nil {
		return nil, fmt.Errorf("parse analytics end date: %w", err)
	}

	periods := make([]PeriodAnalytics, 0)
	periodIndexes := make(map[string]int)
	for _, day := range daily {
		date, err := time.Parse(time.DateOnly, day.Date)
		if err != nil {
			return nil, fmt.Errorf("parse analytics date %q: %w", day.Date, err)
		}
		periodStart := date
		periodEnd := date
		switch granularity {
		case analyticsWeek:
			periodStart = date.AddDate(0, 0, -int((date.Weekday()+6)%7))
			periodEnd = periodStart.AddDate(0, 0, 6)
		case analyticsMonth:
			periodStart = time.Date(date.Year(), date.Month(), 1, 0, 0, 0, 0, time.UTC)
			periodEnd = periodStart.AddDate(0, 1, -1)
		default:
			return nil, fmt.Errorf("unknown analytics granularity %d", granularity)
		}
		key := periodStart.Format(time.DateOnly)
		index, exists := periodIndexes[key]
		if !exists {
			start := periodStart
			if start.Before(rangeStart) {
				start = rangeStart
			}
			end := periodEnd
			if end.After(rangeEnd) {
				end = rangeEnd
			}
			index = len(periods)
			periodIndexes[key] = index
			periods = append(periods, PeriodAnalytics{
				PeriodStart: start.Format(time.DateOnly),
				PeriodEnd:   end.Format(time.DateOnly),
			})
		}
		period := &periods[index]
		period.ScheduledQuests += day.ScheduledQuests
		period.CompletedQuests += day.CompletedQuests
		period.MissedQuests += day.MissedQuests
		period.QuestEarnedXP += day.QuestEarnedXP
		period.AppliedPenaltyXP += day.AppliedPenaltyXP
		period.DailyNetXP += day.DailyNetXP
		period.EarnedXP += day.EarnedXP
		period.LostXP += day.LostXP
		period.XPDelta += day.XPDelta
	}
	for index := range periods {
		period := &periods[index]
		if period.ScheduledQuests > 0 {
			period.CompletionRate = roundPercent(
				float64(period.CompletedQuests) / float64(period.ScheduledQuests) * 100,
			)
		}
	}
	return periods, nil
}

func roundPercent(value float64) float64 {
	return float64(int(value*100+0.5)) / 100
}
