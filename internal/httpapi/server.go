package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"

	"lifeos/internal/auth"
	"lifeos/internal/life"
	"lifeos/web"
)

type Config struct {
	SecureCookies bool
}

type Server struct {
	service     *life.Service
	authService *auth.Service
	logger      *slog.Logger
	config      Config
	limiter     *authRateLimiter
}

func New(service *life.Service, authService *auth.Service, logger *slog.Logger, config Config) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	return &Server{
		service:     service,
		authService: authService,
		logger:      logger,
		config:      config,
		limiter:     newAuthRateLimiter(),
	}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	static := web.Handler()
	mux.HandleFunc("GET /{$}", s.dashboard)
	mux.HandleFunc("GET /login", s.loginPage)
	mux.Handle("GET /login.js", static)
	mux.Handle("GET /styles.css", static)
	mux.Handle("GET /app.js", static)
	mux.Handle("GET /api.js", static)
	mux.HandleFunc("GET /healthz", s.health)

	mux.HandleFunc("GET /api/v1/auth/session", s.authSession)
	mux.HandleFunc("POST /api/v1/auth/login", s.login)
	mux.HandleFunc("POST /api/v1/auth/register", s.register)
	protected := http.NewServeMux()
	protected.HandleFunc("POST /api/v1/auth/logout", s.logout)
	protected.HandleFunc("GET /api/v1/player/profile", s.profile)
	protected.HandleFunc("GET /api/v1/player/xp-transactions", s.xpTransactions)
	protected.HandleFunc("GET /api/v1/analytics/daily", s.dailyAnalytics)
	protected.HandleFunc("GET /api/v1/analytics/weekly", s.weeklyAnalytics)
	protected.HandleFunc("GET /api/v1/analytics/monthly", s.monthlyAnalytics)
	protected.HandleFunc("GET /api/v1/analytics/habits", s.habitAnalytics)
	protected.HandleFunc("GET /api/v1/streaks", s.streaks)
	protected.HandleFunc("GET /api/v1/streaks/rewards", s.streakRewards)
	protected.HandleFunc("POST /api/v1/streaks/rewards/{id}/claim", s.claimStreakReward)
	protected.HandleFunc("GET /api/v1/streaks/{habit_id}", s.streak)
	protected.HandleFunc("GET /api/v1/habits", s.habits)
	protected.HandleFunc("POST /api/v1/habits", s.createHabit)
	protected.HandleFunc("PUT /api/v1/habits/{id}", s.updateHabit)
	protected.HandleFunc("PATCH /api/v1/habits/{id}/active", s.setHabitActive)
	protected.HandleFunc("GET /api/v1/quests/today", s.todayQuests)
	protected.HandleFunc("GET /api/v1/quests", s.quests)
	protected.HandleFunc("PATCH /api/v1/quests/{id}/complete", s.completeQuest)
	protected.HandleFunc("PATCH /api/v1/quests/{id}/incomplete", s.incompleteQuest)
	protected.HandleFunc("PATCH /api/v1/quests/{id}/correction", s.correctQuest)
	protected.HandleFunc("GET /api/v1/quests/{id}/corrections", s.questCorrections)
	protected.HandleFunc("GET /api/v1/summaries/today", s.todaySummary)
	protected.HandleFunc("GET /api/v1/summaries", s.summary)
	protected.HandleFunc("POST /api/v1/summaries/{date}/finalize", s.finalizeDay)
	mux.Handle("/api/v1/", s.authenticate(protected))
	return s.securityHeaders(mux)
}

func (s *Server) logMutation(r *http.Request, event string, attributes ...any) {
	session, ok := r.Context().Value(sessionContextKey{}).(auth.SessionRecord)
	if !ok {
		s.logger.Error("cannot log account mutation without authenticated session", "event", event)
		return
	}
	attributes = append(attributes, "account_id", session.AccountID)
	s.logger.Info(event, attributes...)
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) profile(w http.ResponseWriter, r *http.Request) {
	profile, err := s.service.Profile(r.Context())
	if err != nil {
		s.respondError(w, err)
		return
	}
	writeData(w, http.StatusOK, profile)
}

func (s *Server) xpTransactions(w http.ResponseWriter, r *http.Request) {
	limit := 0
	beforeID := int64(0)
	if raw := r.URL.Query().Get("limit"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil {
			s.respondError(w, fmt.Errorf("%w: limit must be an integer", life.ErrInvalidInput))
			return
		}
		limit = value
	}
	if raw := r.URL.Query().Get("before_id"); raw != "" {
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value < 1 {
			s.respondError(w, fmt.Errorf("%w: before_id must be a positive integer", life.ErrInvalidInput))
			return
		}
		beforeID = value
	}
	transactions, err := s.service.XPTransactions(r.Context(), limit, beforeID)
	if err != nil {
		s.respondError(w, err)
		return
	}
	writeData(w, http.StatusOK, transactions)
}

func (s *Server) dailyAnalytics(w http.ResponseWriter, r *http.Request) {
	data, err := s.service.DailyAnalytics(
		r.Context(), r.URL.Query().Get("from"), r.URL.Query().Get("to"),
	)
	if err != nil {
		s.respondError(w, err)
		return
	}
	writeData(w, http.StatusOK, data)
}

func (s *Server) weeklyAnalytics(w http.ResponseWriter, r *http.Request) {
	data, err := s.service.WeeklyAnalytics(
		r.Context(), r.URL.Query().Get("from"), r.URL.Query().Get("to"),
	)
	if err != nil {
		s.respondError(w, err)
		return
	}
	writeData(w, http.StatusOK, data)
}

func (s *Server) monthlyAnalytics(w http.ResponseWriter, r *http.Request) {
	data, err := s.service.MonthlyAnalytics(
		r.Context(), r.URL.Query().Get("from"), r.URL.Query().Get("to"),
	)
	if err != nil {
		s.respondError(w, err)
		return
	}
	writeData(w, http.StatusOK, data)
}

func (s *Server) habitAnalytics(w http.ResponseWriter, r *http.Request) {
	data, err := s.service.HabitAnalytics(
		r.Context(), r.URL.Query().Get("from"), r.URL.Query().Get("to"),
	)
	if err != nil {
		s.respondError(w, err)
		return
	}
	writeData(w, http.StatusOK, data)
}

func (s *Server) streaks(w http.ResponseWriter, r *http.Request) {
	streaks, err := s.service.Streaks(r.Context())
	if err != nil {
		s.respondError(w, err)
		return
	}
	writeData(w, http.StatusOK, streaks)
}

func (s *Server) streak(w http.ResponseWriter, r *http.Request) {
	habitID, err := pathValueID(r.PathValue("habit_id"), "habit_id")
	if err != nil {
		s.respondError(w, err)
		return
	}
	streak, err := s.service.Streak(r.Context(), habitID)
	if err != nil {
		s.respondError(w, err)
		return
	}
	writeData(w, http.StatusOK, streak)
}

func (s *Server) streakRewards(w http.ResponseWriter, r *http.Request) {
	rewards, err := s.service.StreakRewards(r.Context())
	if err != nil {
		s.respondError(w, err)
		return
	}
	writeData(w, http.StatusOK, rewards)
}

func (s *Server) claimStreakReward(w http.ResponseWriter, r *http.Request) {
	claim, err := s.service.ClaimStreakReward(r.Context(), r.PathValue("id"))
	if err != nil {
		s.respondError(w, err)
		return
	}
	s.logMutation(
		r,
		"streak reward claimed",
		"claim_id", claim.ID,
		"streak_instance_id", claim.StreakInstanceID,
		"milestone_days", claim.MilestoneDays,
		"reward_xp", claim.RewardXP,
	)
	writeData(w, http.StatusCreated, claim)
}

func (s *Server) habits(w http.ResponseWriter, r *http.Request) {
	habits, err := s.service.Habits(r.Context())
	if err != nil {
		s.respondError(w, err)
		return
	}
	writeData(w, http.StatusOK, habits)
}

func (s *Server) createHabit(w http.ResponseWriter, r *http.Request) {
	var input life.HabitInput
	if err := decodeJSON(w, r, &input); err != nil {
		s.respondError(w, err)
		return
	}
	habit, err := s.service.CreateHabit(r.Context(), input)
	if err != nil {
		s.respondError(w, err)
		return
	}
	s.logMutation(r, "habit created", "habit_id", habit.ID)
	writeData(w, http.StatusCreated, habit)
}

func (s *Server) updateHabit(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		s.respondError(w, err)
		return
	}
	var input life.HabitInput
	if err := decodeJSON(w, r, &input); err != nil {
		s.respondError(w, err)
		return
	}
	habit, err := s.service.UpdateHabit(r.Context(), id, input)
	if err != nil {
		s.respondError(w, err)
		return
	}
	s.logMutation(r, "habit updated", "habit_id", habit.ID)
	writeData(w, http.StatusOK, habit)
}

func (s *Server) setHabitActive(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		s.respondError(w, err)
		return
	}
	var input struct {
		Active *bool `json:"active"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		s.respondError(w, err)
		return
	}
	if input.Active == nil {
		s.respondError(w, fmt.Errorf("%w: active is required", life.ErrInvalidInput))
		return
	}
	habit, err := s.service.SetHabitActive(r.Context(), id, *input.Active)
	if err != nil {
		s.respondError(w, err)
		return
	}
	s.logMutation(r, "habit active state changed", "habit_id", habit.ID, "active", habit.Active)
	writeData(w, http.StatusOK, habit)
}

func (s *Server) todayQuests(w http.ResponseWriter, r *http.Request) {
	quests, err := s.service.Quests(r.Context(), "")
	if err != nil {
		s.respondError(w, err)
		return
	}
	writeData(w, http.StatusOK, quests)
}

func (s *Server) quests(w http.ResponseWriter, r *http.Request) {
	quests, err := s.service.Quests(r.Context(), r.URL.Query().Get("date"))
	if err != nil {
		s.respondError(w, err)
		return
	}
	writeData(w, http.StatusOK, quests)
}

func (s *Server) completeQuest(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		s.respondError(w, err)
		return
	}
	quest, err := s.service.CompleteQuest(r.Context(), id)
	if err != nil {
		s.respondError(w, err)
		return
	}
	s.logMutation(r, "quest completed", "quest_id", quest.ID, "date", quest.Date)
	writeData(w, http.StatusOK, quest)
}

func (s *Server) incompleteQuest(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		s.respondError(w, err)
		return
	}
	quest, err := s.service.SetQuestIncomplete(r.Context(), id)
	if err != nil {
		s.respondError(w, err)
		return
	}
	s.logMutation(r, "quest marked incomplete", "quest_id", quest.ID, "date", quest.Date)
	writeData(w, http.StatusOK, quest)
}

func (s *Server) correctQuest(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		s.respondError(w, err)
		return
	}
	var input struct {
		Completed *bool  `json:"completed"`
		Reason    string `json:"reason"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		s.respondError(w, err)
		return
	}
	if input.Completed == nil {
		s.respondError(w, fmt.Errorf("%w: completed is required", life.ErrInvalidInput))
		return
	}
	result, err := s.service.CorrectQuest(r.Context(), id, *input.Completed, input.Reason)
	if err != nil {
		s.respondError(w, err)
		return
	}
	correctionRecorded := result.Correction != nil
	var xpDelta int64
	if correctionRecorded {
		xpDelta = result.Correction.XPDelta
	}
	s.logMutation(
		r,
		"quest corrected",
		"quest_id", result.Quest.ID,
		"date", result.Quest.Date,
		"completed", result.Quest.Completed,
		"correction_recorded", correctionRecorded,
		"xp_delta", xpDelta,
	)
	writeData(w, http.StatusOK, result)
}

func (s *Server) questCorrections(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		s.respondError(w, err)
		return
	}
	corrections, err := s.service.QuestCorrections(r.Context(), id)
	if err != nil {
		s.respondError(w, err)
		return
	}
	writeData(w, http.StatusOK, corrections)
}

func (s *Server) todaySummary(w http.ResponseWriter, r *http.Request) {
	summary, err := s.service.Summary(r.Context(), "")
	if err != nil {
		s.respondError(w, err)
		return
	}
	writeData(w, http.StatusOK, summary)
}

func (s *Server) summary(w http.ResponseWriter, r *http.Request) {
	summary, err := s.service.Summary(r.Context(), r.URL.Query().Get("date"))
	if err != nil {
		s.respondError(w, err)
		return
	}
	writeData(w, http.StatusOK, summary)
}

func (s *Server) finalizeDay(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Confirm *bool `json:"confirm"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		s.respondError(w, err)
		return
	}
	if input.Confirm == nil {
		s.respondError(w, fmt.Errorf("%w: confirm is required", life.ErrInvalidInput))
		return
	}
	summary, err := s.service.FinalizeDay(r.Context(), r.PathValue("date"), *input.Confirm)
	if err != nil {
		s.respondError(w, err)
		return
	}
	s.logMutation(
		r,
		"daily quests finalized",
		"date", summary.Date,
		"completed_quests", summary.CompletedQuests,
		"missed_quests", summary.MissedQuests,
		"applied_penalty_xp", summary.AppliedPenaltyXP,
	)
	writeData(w, http.StatusOK, summary)
}

func (s *Server) respondError(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	code := "internal_error"
	message := "An unexpected error occurred."
	switch {
	case errors.Is(err, life.ErrInvalidInput):
		status, code, message = http.StatusBadRequest, "invalid_input", err.Error()
	case errors.Is(err, life.ErrNotFound):
		status, code, message = http.StatusNotFound, "not_found", "The requested resource was not found."
	case errors.Is(err, life.ErrConflict):
		status, code, message = http.StatusConflict, "conflict", "The requested change conflicts with existing data."
	case errors.Is(err, life.ErrFinalized):
		status, code, message = http.StatusConflict, "day_finalized", "Quests on a finalized day cannot be changed."
	case errors.Is(err, life.ErrDateLocked):
		status, code, message = http.StatusConflict, "date_locked", "The quest is outside the two-day correction window."
	case errors.Is(err, life.ErrFinalizeDate):
		status, code, message = http.StatusConflict, "date_not_eligible", "Only dates before the player's local today can be finalized."
	case errors.Is(err, life.ErrAlreadyClaimed):
		status, code, message = http.StatusConflict, "reward_already_claimed", "This streak reward has already been claimed."
	case errors.Is(err, life.ErrRewardNotEligible):
		status, code, message = http.StatusConflict, "reward_not_eligible", "This streak reward is no longer eligible."
	case errors.Is(err, life.ErrAccountRequired):
		status, code, message = http.StatusUnauthorized, "unauthorized", "Sign in to continue."
	default:
		s.logger.Error("request failed", "error", err)
	}
	writeJSON(w, status, map[string]any{
		"error": map[string]string{
			"code":    code,
			"message": message,
		},
	})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, destination any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return fmt.Errorf("%w: invalid JSON body: %v", life.ErrInvalidInput, err)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return fmt.Errorf("%w: request body must contain one JSON value", life.ErrInvalidInput)
	}
	return nil
}

func pathID(r *http.Request) (int64, error) {
	return pathValueID(r.PathValue("id"), "id")
}

func pathValueID(value, name string) (int64, error) {
	id, err := strconv.ParseInt(value, 10, 64)
	if err != nil || id < 1 {
		return 0, fmt.Errorf("%w: %s must be a positive integer", life.ErrInvalidInput, name)
	}
	return id, nil
}

func writeData(w http.ResponseWriter, status int, value any) {
	writeJSON(w, status, map[string]any{"data": value})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		slog.Error("write JSON response", "error", err)
	}
}
