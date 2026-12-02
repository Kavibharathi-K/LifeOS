package life

import "errors"

var (
	ErrInvalidInput      = errors.New("invalid input")
	ErrNotFound          = errors.New("not found")
	ErrConflict          = errors.New("conflict")
	ErrFinalized         = errors.New("day is finalized")
	ErrDateLocked        = errors.New("quest date is locked for editing")
	ErrFinalizeDate      = errors.New("only a past local date can be finalized")
	ErrAlreadyClaimed    = errors.New("streak reward already claimed")
	ErrRewardNotEligible = errors.New("streak reward is not eligible")
	ErrAccountRequired   = errors.New("authenticated account is required")
)
