package life

import (
	"cmp"
	"math"
	"slices"
)

func (c StreakMilestoneConfiguration) RewardFor(days int) (int64, bool) {
	for _, milestone := range c.Milestones {
		if milestone.Days == days {
			return milestone.RewardXP, true
		}
	}
	for _, extension := range c.Extensions {
		if days < extension.FirstDays || extension.StepDays <= 0 ||
			(days-extension.FirstDays)%extension.StepDays != 0 {
			continue
		}
		steps := int64((days - extension.FirstDays) / extension.StepDays)
		if extension.RewardIncrement > 0 &&
			steps > (math.MaxInt64-extension.FirstRewardXP)/extension.RewardIncrement {
			return 0, false
		}
		return extension.FirstRewardXP + steps*extension.RewardIncrement, true
	}
	return 0, false
}

func (c StreakMilestoneConfiguration) MilestonesThrough(maxDays int) []StreakMilestone {
	milestonesByDay := make(map[int]int64)
	for _, milestone := range c.Milestones {
		if milestone.Days > 0 && milestone.Days <= maxDays {
			milestonesByDay[milestone.Days] = milestone.RewardXP
		}
	}
	for _, extension := range c.Extensions {
		if extension.FirstDays <= 0 || extension.StepDays <= 0 || extension.FirstDays > maxDays {
			continue
		}
		for day := extension.FirstDays; day <= maxDays; {
			if _, exists := milestonesByDay[day]; !exists {
				if reward, ok := c.RewardFor(day); ok {
					milestonesByDay[day] = reward
				}
			}
			if day > maxDays-extension.StepDays {
				break
			}
			day += extension.StepDays
		}
	}
	milestones := make([]StreakMilestone, 0, len(milestonesByDay))
	for days, reward := range milestonesByDay {
		milestones = append(milestones, StreakMilestone{Days: days, RewardXP: reward})
	}
	slices.SortFunc(milestones, func(a, b StreakMilestone) int {
		return cmp.Compare(a.Days, b.Days)
	})
	return milestones
}

func (c StreakMilestoneConfiguration) Progress(currentDays int) (int, int64, float64, bool) {
	if currentDays < 0 {
		currentDays = 0
	}
	previousDay := 0
	nextDay := math.MaxInt
	for _, milestone := range c.Milestones {
		switch {
		case milestone.Days <= currentDays && milestone.Days > previousDay:
			previousDay = milestone.Days
		case milestone.Days > currentDays && milestone.Days < nextDay:
			nextDay = milestone.Days
		}
	}
	for _, extension := range c.Extensions {
		if extension.FirstDays <= 0 || extension.StepDays <= 0 {
			continue
		}
		if currentDays < extension.FirstDays {
			if extension.FirstDays < nextDay {
				nextDay = extension.FirstDays
			}
			continue
		}
		steps := (currentDays - extension.FirstDays) / extension.StepDays
		extensionPrevious := extension.FirstDays + steps*extension.StepDays
		if extensionPrevious > previousDay {
			previousDay = extensionPrevious
		}
		if extensionPrevious <= math.MaxInt-extension.StepDays {
			extensionNext := extensionPrevious + extension.StepDays
			if extensionNext < nextDay {
				nextDay = extensionNext
			}
		}
	}
	if nextDay == math.MaxInt {
		return 0, 0, 0, false
	}
	reward, ok := c.RewardFor(nextDay)
	if !ok {
		return 0, 0, 0, false
	}
	progress := float64(currentDays-previousDay) / float64(nextDay-previousDay) * 100
	if previousDay == nextDay {
		progress = 0
	}
	return nextDay, reward, math.Round(progress*100) / 100, true
}
