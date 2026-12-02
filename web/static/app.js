import { api, setCSRFToken } from "./api.js";

const $ = (selector) => document.querySelector(selector);
const numberFormat = new Intl.NumberFormat(undefined, { maximumFractionDigits: 0 });
const percentFormat = new Intl.NumberFormat(undefined, { maximumFractionDigits: 0 });
const transactionPageSize = 10;
const state = {
  profile: null,
  summary: null,
  quests: [],
  streaks: [],
  rewards: [],
  habits: [],
  dailyAnalytics: [],
  transactions: [],
  hasMoreTransactions: false,
  todayDate: "",
  selectedDate: "",
  analyticsRange: "week",
  pendingCorrection: null,
  editingHabitID: null,
  busy: new Set(),
  loadID: 0,
  analyticsLoadID: 0,
  historyLoadID: 0,
  transactionsLoading: false,
  toastTimer: 0,
};

const correctionDialog = $("#correction-dialog");
const finalizeDialog = $("#finalize-dialog");
const habitDialog = $("#habit-dialog");

function text(selector, value) {
  $(selector).textContent = value;
}

function formatXP(value) {
  return numberFormat.format(value);
}

function formatDate(dateString, options = {}) {
  const [year, month, day] = dateString.split("-").map(Number);
  const date = new Date(Date.UTC(year, month - 1, day, 12));
  return new Intl.DateTimeFormat(undefined, {
    timeZone: "UTC",
    weekday: "short",
    month: "short",
    day: "numeric",
    ...options,
  }).format(date);
}

function shiftDate(dateString, days) {
  const [year, month, day] = dateString.split("-").map(Number);
  const date = new Date(Date.UTC(year, month - 1, day + days));
  return [
    date.getUTCFullYear(),
    String(date.getUTCMonth() + 1).padStart(2, "0"),
    String(date.getUTCDate()).padStart(2, "0"),
  ].join("-");
}

function daysBetween(fromDate, toDate) {
  const [fromYear, fromMonth, fromDay] = fromDate.split("-").map(Number);
  const [toYear, toMonth, toDay] = toDate.split("-").map(Number);
  const from = Date.UTC(fromYear, fromMonth - 1, fromDay);
  const to = Date.UTC(toYear, toMonth - 1, toDay);
  return Math.round((to - from) / 86_400_000);
}

function isToday() {
  return state.selectedDate === state.todayDate;
}

function isWithinCorrectionWindow() {
  const age = daysBetween(state.selectedDate, state.todayDate);
  return age >= 0 && age <= 2;
}

function canEditQuests() {
  return isToday()
    ? !state.summary.finalized
    : isWithinCorrectionWindow();
}

function element(tagName, className = "", content = "") {
  const node = document.createElement(tagName);
  if (className) {
    node.className = className;
  }
  if (content !== "") {
    node.textContent = content;
  }
  return node;
}

function setProgress(trackSelector, barSelector, value) {
  const percentage = Math.min(100, Math.max(0, value));
  $(trackSelector).setAttribute("aria-valuenow", String(percentage));
  $(barSelector).style.width = `${percentage}%`;
}

function initials(name) {
  return Array.from(name.trim())[0]?.toLocaleUpperCase() || "P";
}

function renderProfile(profile) {
  const name = profile.player_name || "Player";
  const letter = initials(name);
  text("#header-player-name", name);
  text("#player-name", name);
  text("#header-avatar", letter);
  text("#player-avatar", letter);
  text("#rank-chip", profile.current_rank || "Unranked");
  text("#lifetime-xp", formatXP(profile.lifetime_xp));
  text("#current-level", String(profile.current_level));
  text("#current-rank", profile.current_rank || "—");

  if (profile.at_maximum_configured_level) {
    text("#xp-to-next", "Max level");
    text("#level-progress-text", "100%");
    text("#level-progress-caption", "Maximum configured level reached");
    setProgress("#level-progress-track", "#level-progress-bar", 100);
    return;
  }
  text("#xp-to-next", profile.xp_to_next_level == null
    ? "—"
    : `${formatXP(profile.xp_to_next_level)} XP`);
  const progress = profile.level_progress_percent ?? 0;
  text("#level-progress-text", `${percentFormat.format(progress)}%`);
  text("#level-progress-caption", profile.next_level
    ? `Progress to level ${profile.next_level}`
    : "Progress to your next level");
  setProgress("#level-progress-track", "#level-progress-bar", progress);
}

function renderSummary(summary) {
  const finalized = summary.finalized;
  const rate = summary.completion_rate || 0;
  text("#header-date", formatDate(state.todayDate, {
    weekday: undefined,
    year: undefined,
  }));
  text("#daily-date", formatDate(summary.date, {
    weekday: "long",
    year: "numeric",
  }));

  const stateChip = $("#day-state");
  stateChip.textContent = finalized ? "Finalized" : isToday() ? "Live day" : "Open day";
  stateChip.classList.toggle("is-finalized", finalized);
  stateChip.classList.toggle("is-live", !finalized);

  text("#completion-rate", `${numberFormat.format(rate)}%`);
  text("#quest-count-caption", `${summary.scheduled_quests} scheduled ${summary.scheduled_quests === 1 ? "quest" : "quests"}`);
  text("#scheduled-count", String(summary.scheduled_quests));
  text("#completed-count", String(summary.completed_quests));
  text("#remaining-label", finalized ? "MISSED" : "REMAINING");
  text("#remaining-count", String(finalized ? summary.missed_quests : summary.remaining_quests));
  text("#earned-xp", `+${formatXP(summary.earned_xp)} XP`);
  text("#pending-penalty", `−${formatXP(summary.pending_penalty_xp)} XP`);
  text("#applied-penalty", `−${formatXP(summary.applied_penalty_xp)} XP`);
  text("#daily-total-label", finalized ? "Final net XP" : "Provisional score");
  const provisional = summary.earned_xp - summary.pending_penalty_xp;
  const netXP = finalized ? summary.net_xp : provisional;
  text("#daily-total", `${netXP > 0 ? "+" : ""}${formatXP(netXP)} XP`);
  setProgress("#daily-progress-track", "#daily-progress-bar", rate);

  const finalizeButton = $("#finalize-day");
  const canFinalize = !isToday() && summary.date < state.todayDate && !finalized;
  finalizeButton.hidden = !canFinalize;
  finalizeButton.disabled = state.busy.has("finalize");
  if (finalized) {
    text("#finalize-hint", isWithinCorrectionWindow()
      ? "Finalized results are recorded. Recent corrections remain available with an audit reason."
      : "This quest log is locked. Applied penalties and the final daily score are recorded.");
  } else if (isToday()) {
    text("#finalize-hint", "Pending penalties stay unapplied until this local day has ended.");
  } else if (canFinalize) {
    text("#finalize-hint", "Finalize this past day to apply penalties and lock its quest log.");
  } else {
    text("#finalize-hint", "This date is in the future and cannot be finalized.");
  }
}

function questStatus(quest) {
  if (quest.completed) {
    return { label: "Completed", className: "status-complete" };
  }
  if (quest.finalized) {
    return { label: "Missed", className: "status-applied" };
  }
  return { label: "In progress", className: "status-pending" };
}

function renderQuests() {
  const list = $("#quest-list");
  list.replaceChildren();
  $("#quest-empty").hidden = state.quests.length !== 0;
  $("#quest-counter").textContent = String(state.quests.length);
  const editable = canEditQuests();
  const historical = !isToday();
  text("#quest-description", state.summary.finalized
    ? editable
      ? "This day is finalized. Recent corrections are available with an audit reason."
      : "This day is finalized. Its quest history is read-only."
    : historical && !isWithinCorrectionWindow()
      ? "Older than the correction window. Quest history is read-only."
      : historical
        ? "Recent history can be corrected with a reason."
        : "Complete a quest to earn its XP reward.");
  if (state.quests.length === 0) {
    return;
  }

  for (const quest of state.quests) {
    const row = element("article", "quest-row");
    if (quest.completed) {
      row.classList.add("is-completed");
    }
    if (!editable) {
      row.classList.add("is-locked");
    }

    const symbol = element("div", "quest-symbol", quest.habit_name.slice(0, 2).toLocaleUpperCase());
    symbol.setAttribute("aria-hidden", "true");
    const main = element("div", "quest-main");
    const titleLine = element("div", "quest-title-line");
    titleLine.append(
      element("h3", "quest-title", quest.habit_name),
      element("span", "difficulty-chip", quest.difficulty),
    );
    const meta = element("div", "quest-meta");
    const status = questStatus(quest);
    const statusNode = element("span", `quest-status ${status.className}`, status.label);
    meta.append(statusNode);
    if (!quest.completed && !quest.finalized) {
      meta.append(element("span", "quest-status status-pending",
        `−${formatXP(quest.miss_penalty)} XP pending`));
    } else if (!quest.completed && quest.finalized) {
      meta.append(element("span", "quest-status status-applied",
        `−${formatXP(quest.miss_penalty)} XP applied`));
    }
    main.append(titleLine, meta);

    const actionArea = element("div", "quest-action-area");
    const reward = element("span", "quest-reward", `+${formatXP(quest.completion_xp)} XP`);
    actionArea.append(reward);
    if (editable) {
      const action = element("button", `quest-action${quest.completed ? " is-completed" : ""}`,
        quest.completed ? "✓" : "○");
      action.type = "button";
      action.dataset.questAction = "toggle";
      action.dataset.questId = String(quest.id);
      action.disabled = state.busy.has(`quest:${quest.id}`);
      action.setAttribute("aria-pressed", String(quest.completed));
      action.setAttribute("aria-label", `${historical ? "Correct" : "Mark"} ${quest.habit_name} ${quest.completed ? "incomplete" : "complete"}`);
      action.title = action.getAttribute("aria-label");
      actionArea.append(action);
    } else {
      const lockedStatus = element("span", "quest-locked-label", state.summary.finalized ? "Locked" : "Read only");
      lockedStatus.setAttribute("aria-label", lockedStatus.textContent);
      actionArea.append(lockedStatus);
    }
    row.append(symbol, main, actionArea);
    list.append(row);
  }
}

function renderStreaks(streaks) {
  const list = $("#streak-list");
  list.replaceChildren();
  if (streaks.length === 0) {
    list.append(element("p", "empty-inline", "No active habits yet."));
    return;
  }
  for (const streak of streaks) {
    const row = element("article", "streak-row");
    const top = element("div", "streak-topline");
    const current = element("span", "streak-current", String(streak.current_streak));
    current.append(element("span", "", ` day${streak.current_streak === 1 ? "" : "s"}`));
    top.append(
      element("span", "streak-habit", streak.habit_name),
      current,
    );
    const progress = document.createElement("div");
    progress.className = "streak-progress";
    progress.setAttribute("role", "progressbar");
    progress.setAttribute("aria-label", `${streak.habit_name} milestone progress`);
    progress.setAttribute("aria-valuemin", "0");
    progress.setAttribute("aria-valuemax", "100");
    const bar = document.createElement("span");
    const progressValue = streak.progress_to_next_milestone_percent ?? 0;
    progress.setAttribute("aria-valuenow", String(progressValue));
    bar.style.width = `${Math.min(100, Math.max(0, progressValue))}%`;
    progress.append(bar);
    const bottom = element("div", "streak-bottomline");
    bottom.append(
      element("span", "streak-next", streak.next_milestone_days
        ? `Next: ${streak.next_milestone_days} days · +${formatXP(streak.next_milestone_reward_xp)} XP`
        : "No milestone configured"),
      element("span", "", `Best ${streak.best_streak}`),
    );
    row.append(top, progress, bottom);
    list.append(row);
  }
}

function renderRewards(rewards) {
  const list = $("#reward-list");
  list.replaceChildren();
  $("#reward-count").textContent = String(rewards.length);
  $("#rewards-empty").hidden = rewards.length !== 0;
  if (rewards.length === 0) {
    return;
  }
  for (const reward of rewards) {
    const item = element("article", "reward-item");
    const copy = element("div", "reward-copy");
    copy.append(
      element("strong", "", reward.habit_name),
      element("span", "", `${reward.milestone_days}-day milestone · ${reward.streak_length}-day streak`),
    );
    const claim = element("button", "claim-button", `Claim +${formatXP(reward.reward_xp)} XP`);
    claim.type = "button";
    claim.dataset.claimReward = reward.id;
    claim.disabled = state.busy.has(`reward:${reward.id}`);
    claim.setAttribute("aria-label", `Claim ${reward.reward_xp} XP for ${reward.habit_name}, ${reward.milestone_days}-day milestone`);
    item.append(copy, claim);
    list.append(item);
  }
}

function formatSchedule(activeDays) {
  const weekdays = ["Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"];
  if (activeDays.length === 7) {
    return "Daily";
  }
  return activeDays.map((day) => weekdays[day - 1]).filter(Boolean).join(", ") || "No days";
}

function renderHabits(habits) {
  const list = $("#habit-list");
  list.replaceChildren();
  $("#habits-empty").hidden = habits.length !== 0;
  $("#habits-error").hidden = true;
  for (const habit of habits) {
    const row = element("article", "habit-config-row");
    const name = element("div", "habit-config-name");
    name.append(
      element("strong", "", habit.name),
      element("span", "", habit.difficulty),
    );
    const values = element("div", "habit-config-value");
    values.append(
      element("span", "", `+${formatXP(habit.completion_xp)} XP reward`),
      element("small", "", `−${formatXP(habit.miss_penalty)} XP penalty`),
    );
    const schedule = element("span", "schedule-value", formatSchedule(habit.active_days));
    schedule.title = schedule.textContent;
    const status = element("span", `habit-status${habit.active ? "" : " is-inactive"}`,
      habit.active ? "● Active" : "○ Paused");
    const actions = element("div", "habit-row-actions");
    const edit = element("button", "small-button", "Edit");
    edit.type = "button";
    edit.dataset.habitEdit = String(habit.id);
    edit.setAttribute("aria-label", `Edit ${habit.name}`);
    const toggle = element("button", "small-button", habit.active ? "Pause" : "Activate");
    toggle.type = "button";
    toggle.dataset.habitActive = String(habit.id);
    toggle.dataset.nextActive = String(!habit.active);
    toggle.disabled = state.busy.has(`habit:${habit.id}`);
    toggle.setAttribute("aria-label", `${habit.active ? "Pause" : "Activate"} ${habit.name}`);
    actions.append(edit, toggle);
    row.append(name, values, schedule, status, actions);
    list.append(row);
  }
}

function openHabitDialog(habit = null) {
  const form = $("#habit-form");
  form.reset();
  state.editingHabitID = habit?.id ?? null;
  text("#habit-dialog-title", habit ? "Edit habit" : "Add a habit");
  text("#habit-form-error", "");
  $("#habit-form-error").hidden = true;
  $("#save-habit").disabled = false;
  $("#habit-name").value = habit?.name ?? "";
  $("#habit-difficulty").value = habit?.difficulty ?? "Easy";
  $("#habit-xp").value = habit ? String(habit.completion_xp) : "";
  $("#habit-penalty").value = habit ? String(habit.miss_penalty) : "";
  $("#habit-start-date").value = habit?.start_date ?? "";
  for (const checkbox of form.querySelectorAll("input[name='active_days']")) {
    checkbox.checked = habit
      ? habit.active_days.includes(Number(checkbox.value))
      : true;
  }
  habitDialog.showModal();
  $("#habit-name").focus();
}

function currentAnalyticsWeekStart(date) {
  const weekday = new Date(`${date}T00:00:00Z`).getUTCDay();
  const daysSinceMonday = (weekday + 6) % 7;
  return shiftDate(date, -daysSinceMonday);
}

function currentAnalyticsMonthStart(date) {
  return `${date.slice(0, 7)}-01`;
}

function renderHabitAnalytics(habits) {
  const list = $("#habit-analytics");
  list.replaceChildren();
  if (habits.length === 0) {
    list.append(element("p", "empty-inline", "No habit results for this range."));
    return;
  }
  for (const habit of habits) {
    const row = element("article", "habit-analytics-row");
    const name = element("div", "habit-analytics-name");
    name.append(
      element("strong", "", habit.habit_name),
      element("span", "", `${habit.difficulty} · Current ${habit.current_streak} · Best ${habit.best_streak}`),
    );
    const rate = element("div", "habit-rate");
    const track = element("div", "habit-rate-track");
    const bar = document.createElement("span");
    bar.style.width = `${Math.min(100, Math.max(0, habit.completion_rate))}%`;
    track.append(bar);
    rate.append(track, element("strong", "", `${percentFormat.format(habit.completion_rate)}%`));
    const questCount = element("p", "habit-analytics-meta",
      `${habit.completed_quests}/${habit.scheduled_quests} complete · ${habit.missed_quests} missed`);
    const xpValue = element("p", "habit-analytics-meta",
      `+${formatXP(habit.earned_xp)} XP · −${formatXP(habit.applied_penalty_xp)} penalty`);
    row.append(name, rate, questCount, xpValue);
    list.append(row);
  }
}

function renderBarChart(selector, days, valueFor, kind) {
  const chart = $(selector);
  chart.replaceChildren();
  chart.setAttribute("aria-label", kind === "completion"
    ? `Daily completion trend for ${days.length} days`
    : `Daily net XP activity for ${days.length} days`);
  const maximum = kind === "completion"
    ? 100
    : Math.max(1, ...days.map((day) => Math.abs(valueFor(day))));
  const tickEvery = Math.max(1, Math.ceil(days.length / 6));
  days.forEach((day, index) => {
    const value = valueFor(day);
    const column = element("div", "chart-column");
    const displayDate = formatDate(day.date, { month: "short", day: "numeric" });
    const displayValue = kind === "completion"
      ? `${percentFormat.format(value)}%`
      : `${value > 0 ? "+" : ""}${formatXP(value)} XP`;
    column.title = `${displayDate}: ${displayValue}`;
    column.setAttribute("aria-hidden", "true");
    const track = element("div", "chart-bar-track");
    const bar = document.createElement("span");
    bar.className = "chart-bar";
    if (kind === "xp" && value < 0) {
      bar.classList.add("is-negative");
    } else if (value === 0) {
      bar.classList.add("is-zero");
    }
    const height = value === 0 ? 2 : Math.max(2, Math.abs(value) / maximum * 100);
    bar.style.height = `${height}%`;
    track.append(bar);
    const tick = element("span", "chart-tick",
      index % tickEvery === 0 || index === days.length - 1
        ? formatDate(day.date, { weekday: undefined, year: undefined })
        : "");
    column.append(track, tick);
    chart.append(column);
  });
}

function renderAnalytics(daily, weekly, monthly, habits, fromDate, toDate) {
  state.dailyAnalytics = daily;
  const week = weekly[weekly.length - 1];
  const month = monthly[monthly.length - 1];
  text("#week-completion", `${percentFormat.format(week?.completion_rate ?? 0)}%`);
  text("#week-quest-count", `${week?.completed_quests ?? 0} / ${week?.scheduled_quests ?? 0} quests complete`);
  text("#month-completion", `${percentFormat.format(month?.completion_rate ?? 0)}%`);
  text("#month-quest-count", `${month?.completed_quests ?? 0} / ${month?.scheduled_quests ?? 0} quests complete`);

  const earned = daily.reduce((total, day) => total + day.earned_xp, 0);
  const delta = daily.reduce((total, day) => total + day.xp_delta, 0);
  text("#range-earned-xp", `+${formatXP(earned)} XP`);
  text("#range-xp-delta", `${delta > 0 ? "+" : ""}${formatXP(delta)} net XP`);
  text("#analytics-range-caption",
    `${formatDate(fromDate, { weekday: undefined, year: undefined })} – ${formatDate(toDate, { weekday: undefined, year: undefined })} · ${daily.length} local days`);

  renderBarChart("#completion-chart", daily, (day) => day.completion_rate, "completion");
  renderBarChart("#xp-chart", daily, (day) => day.xp_delta, "xp");
  text("#completion-start-date", formatDate(fromDate, { weekday: undefined, year: undefined }));
  text("#completion-end-date", formatDate(toDate, { weekday: undefined, year: undefined }));
  text("#xp-start-date", formatDate(fromDate, { weekday: undefined, year: undefined }));
  text("#xp-end-date", formatDate(toDate, { weekday: undefined, year: undefined }));
  renderHabitAnalytics(habits);
}

function showInlineError(selector, message) {
  text(selector, message);
  $(selector).hidden = false;
}

async function refreshSecondary(todayDate, dashboardLoadID) {
  const loadID = ++state.analyticsLoadID;
  state.historyLoadID++;
  const fromDate = state.analyticsRange === "week"
    ? currentAnalyticsWeekStart(todayDate)
    : state.analyticsRange === "month"
      ? currentAnalyticsMonthStart(todayDate)
      : shiftDate(todayDate, 1 - 90);
  const weekDate = currentAnalyticsWeekStart(todayDate);
  const monthDate = currentAnalyticsMonthStart(todayDate);
  const [daily, weekly, monthly, habits, transactions] = await Promise.allSettled([
    api.dailyAnalytics(fromDate, todayDate),
    api.weeklyAnalytics(weekDate, todayDate),
    api.monthlyAnalytics(monthDate, todayDate),
    api.habitAnalytics(fromDate, todayDate),
    api.transactions(transactionPageSize + 1),
  ]);
  if (dashboardLoadID !== state.loadID || loadID !== state.analyticsLoadID) {
    return;
  }

  const analyticsErrors = [];
  if (daily.status === "fulfilled" && weekly.status === "fulfilled" &&
      monthly.status === "fulfilled" && habits.status === "fulfilled") {
    renderAnalytics(daily.value, weekly.value, monthly.value, habits.value, fromDate, todayDate);
  } else {
    for (const [label, result] of [
      ["daily analytics", daily],
      ["weekly analytics", weekly],
      ["monthly analytics", monthly],
      ["habit analytics", habits],
    ]) {
      if (result.status === "rejected") {
        analyticsErrors.push(`${label}: ${result.reason.message || "request failed"}`);
      }
    }
    showInlineError("#analytics-error", analyticsErrors.join(" · "));
  }
  if (analyticsErrors.length === 0) {
    $("#analytics-error").hidden = true;
  }

  if (transactions.status === "fulfilled") {
    state.transactions = transactions.value.slice(0, transactionPageSize);
    state.hasMoreTransactions = transactions.value.length > transactionPageSize;
    renderTransactions(state.transactions);
    $("#history-error").hidden = true;
  } else {
    showInlineError("#history-error",
      transactions.reason.message || "Could not load XP transaction history.");
  }
}

function renderTransactions(transactions) {
  const list = $("#transaction-list");
  list.replaceChildren();
  $("#history-empty").hidden = transactions.length !== 0;
  const loadOlder = $("#load-older-transactions");
  loadOlder.hidden = !state.hasMoreTransactions;
  loadOlder.disabled = state.transactionsLoading;
  for (const transaction of transactions) {
    const row = element("article", "transaction-row");
    const type = element("span", "transaction-type",
      transaction.type.replaceAll("_", " "));
    const copy = element("div", "transaction-copy");
    const createdAt = new Date(transaction.created_at);
    const timestamp = Number.isNaN(createdAt.getTime())
      ? transaction.created_at
      : new Intl.DateTimeFormat(undefined, {
        timeZone: state.profile.timezone,
        dateStyle: "medium",
        timeStyle: "short",
      }).format(createdAt);
    copy.append(
      element("strong", "", transaction.description),
      element("span", "", timestamp),
    );
    const amount = element("strong", "transaction-amount",
      `${transaction.amount > 0 ? "+" : "−"}${formatXP(Math.abs(transaction.amount))} XP`);
    amount.classList.add(transaction.amount >= 0 ? "is-positive" : "is-negative");
    row.append(type, copy, amount);
    list.append(row);
  }
}

$("#load-older-transactions").addEventListener("click", async () => {
  if (state.transactionsLoading || !state.hasMoreTransactions) {
    return;
  }
  const lastTransaction = state.transactions[state.transactions.length - 1];
  if (!lastTransaction) {
    return;
  }

  const historyLoadID = state.historyLoadID;
  state.transactionsLoading = true;
  $("#load-older-transactions").disabled = true;
  $("#history-error").hidden = true;
  try {
    const olderTransactions = await api.transactions(
      transactionPageSize + 1,
      lastTransaction.id,
    );
    if (historyLoadID !== state.historyLoadID) {
      return;
    }
    state.transactions.push(...olderTransactions.slice(0, transactionPageSize));
    state.hasMoreTransactions = olderTransactions.length > transactionPageSize;
    renderTransactions(state.transactions);
  } catch (error) {
    showInlineError("#history-error",
      error.message || "Could not load older XP transactions.");
  } finally {
    state.transactionsLoading = false;
    $("#load-older-transactions").disabled = false;
  }
});

function showDashboardError(message) {
  text("#dashboard-error-message", message);
  $("#dashboard-error").hidden = false;
}

function hideDashboardError() {
  $("#dashboard-error").hidden = true;
  text("#dashboard-error-message", "");
}

function showToast(message, isError = false) {
  const toast = $("#toast");
  toast.textContent = message;
  toast.classList.toggle("is-error", isError);
  toast.hidden = false;
  window.clearTimeout(state.toastTimer);
  state.toastTimer = window.setTimeout(() => {
    toast.hidden = true;
  }, 3600);
}

function updateDateControls() {
  const input = $("#selected-date");
  input.value = state.selectedDate;
  input.max = state.todayDate;
  $("#previous-day").disabled = !state.selectedDate;
  $("#next-day").disabled = !state.selectedDate || state.selectedDate >= state.todayDate;
}

async function refreshDashboard(date = state.selectedDate) {
  const loadID = ++state.loadID;
  const main = $("#main");
  main.setAttribute("aria-busy", "true");
  try {
    const [profile, todaySummary, streaks, rewards, habits] = await Promise.all([
      api.profile(),
      api.todaySummary(),
      api.streaks(),
      api.rewards(),
      api.habits(),
    ]);
    const selectedDate = date || todaySummary.date;
    const [summary, quests] = selectedDate === todaySummary.date
      ? await Promise.all([Promise.resolve(todaySummary), api.todayQuests()])
      : await Promise.all([api.summary(selectedDate), api.quests(selectedDate)]);
    if (loadID !== state.loadID) {
      return;
    }

    state.profile = profile;
    state.habits = habits;
    state.todayDate = todaySummary.date;
    state.selectedDate = selectedDate;
    state.summary = summary;
    state.quests = quests;
    state.streaks = streaks;
    state.rewards = rewards;
    renderProfile(profile);
    renderSummary(summary);
    renderQuests();
    renderStreaks(streaks);
    renderRewards(rewards);
    renderHabits(habits);
    updateDateControls();
    hideDashboardError();
    void refreshSecondary(todaySummary.date, loadID).catch((error) => {
      if (loadID === state.loadID) {
        showInlineError("#analytics-error", error.message || "Could not render analytics.");
      }
    });
  } catch (error) {
    if (loadID === state.loadID) {
      updateDateControls();
      showDashboardError(error.message || "Could not load the dashboard.");
    }
  } finally {
    if (loadID === state.loadID) {
      main.setAttribute("aria-busy", "false");
    }
  }
}

function openCorrection(quest) {
  state.pendingCorrection = { quest, completed: !quest.completed };
  const desiredStatus = state.pendingCorrection.completed ? "completed" : "incomplete";
  text("#correction-description", `Correct ${quest.habit_name} on ${formatDate(state.selectedDate)} to ${desiredStatus}. This change will be recorded in the audit history.`);
  text("#correction-error", "");
  $("#correction-error").hidden = true;
  $("#correction-reason").value = "";
  $("#submit-correction").disabled = false;
  correctionDialog.showModal();
  $("#correction-reason").focus();
}

function openFinalizeConfirmation() {
  text("#finalize-description", `Finalize ${formatDate(state.selectedDate)}? ${formatXP(state.summary.pending_penalty_xp)} XP in pending penalties will be applied.`);
  text("#finalize-error", "");
  $("#finalize-error").hidden = true;
  $("#confirm-finalize").disabled = false;
  finalizeDialog.showModal();
}

$("#selected-date").addEventListener("change", (event) => {
  if (event.currentTarget.value && event.currentTarget.value <= state.todayDate) {
    refreshDashboard(event.currentTarget.value);
  } else {
    updateDateControls();
  }
});

$("#previous-day").addEventListener("click", () => {
  refreshDashboard(shiftDate(state.selectedDate, -1));
});

$("#next-day").addEventListener("click", () => {
  if (state.selectedDate < state.todayDate) {
    refreshDashboard(shiftDate(state.selectedDate, 1));
  }
});

$("#retry-load").addEventListener("click", () => refreshDashboard(state.selectedDate));

$("#add-habit").addEventListener("click", () => openHabitDialog());

$("#habit-list").addEventListener("click", async (event) => {
  const editButton = event.target.closest("button[data-habit-edit]");
  if (editButton) {
    const habit = state.habits.find((item) => item.id === Number(editButton.dataset.habitEdit));
    if (habit) {
      openHabitDialog(habit);
    }
    return;
  }

  const activeButton = event.target.closest("button[data-habit-active]");
  if (!activeButton) {
    return;
  }
  const habitID = Number(activeButton.dataset.habitActive);
  const nextActive = activeButton.dataset.nextActive === "true";
  const habit = state.habits.find((item) => item.id === habitID);
  if (!habit || state.busy.has(`habit:${habitID}`)) {
    return;
  }
  if (!nextActive && !window.confirm(`Pause "${habit.name}"? No new quests will be generated while it is paused.`)) {
    return;
  }
  state.busy.add(`habit:${habitID}`);
  renderHabits(state.habits);
  try {
    await api.setHabitActive(habitID, nextActive);
    showToast(nextActive ? `${habit.name} activated.` : `${habit.name} paused.`);
    await refreshDashboard(state.selectedDate);
  } catch (error) {
    showToast(error.message || "Could not update this habit.", true);
  } finally {
    state.busy.delete(`habit:${habitID}`);
    renderHabits(state.habits);
  }
});

$("#habit-form").addEventListener("submit", async (event) => {
  event.preventDefault();
  const form = event.currentTarget;
  const activeDays = [...form.querySelectorAll("input[name='active_days']:checked")]
    .map((checkbox) => Number(checkbox.value));
  if (activeDays.length === 0) {
    text("#habit-form-error", "Select at least one active weekday.");
    $("#habit-form-error").hidden = false;
    return;
  }

  const input = {
    name: $("#habit-name").value.trim(),
    difficulty: $("#habit-difficulty").value,
    completion_xp: Number($("#habit-xp").value),
    miss_penalty: Number($("#habit-penalty").value),
    active_days: activeDays,
  };
  const startDate = $("#habit-start-date").value;
  if (startDate) {
    input.start_date = startDate;
  }

  const button = $("#save-habit");
  button.disabled = true;
  try {
    if (state.editingHabitID == null) {
      await api.createHabit(input);
      showToast("Habit created.");
    } else {
      await api.updateHabit(state.editingHabitID, input);
      showToast("Habit updated.");
    }
    habitDialog.close();
    state.editingHabitID = null;
    await refreshDashboard(state.selectedDate);
  } catch (error) {
    text("#habit-form-error", error.message || "Could not save this habit.");
    $("#habit-form-error").hidden = false;
    button.disabled = false;
  }
});

$("#cancel-habit").addEventListener("click", () => {
  habitDialog.close();
  state.editingHabitID = null;
});

document.querySelectorAll("button[data-analytics-range]").forEach((button) => {
  button.addEventListener("click", () => {
    if (!state.todayDate) {
      return;
    }
    state.analyticsRange = button.dataset.analyticsRange;
    document.querySelectorAll("button[data-analytics-range]").forEach((rangeButton) => {
      rangeButton.classList.toggle("is-selected", rangeButton === button);
      rangeButton.setAttribute("aria-pressed", String(rangeButton === button));
    });
    void refreshSecondary(state.todayDate, state.loadID).catch((error) => {
      showInlineError("#analytics-error", error.message || "Could not render analytics.");
    });
  });
});

document.querySelectorAll(".nav-link").forEach((link) => {
  link.addEventListener("click", () => {
    document.querySelectorAll(".nav-link").forEach((item) => {
      item.classList.toggle("is-active", item === link);
    });
  });
});

$("#quest-list").addEventListener("click", async (event) => {
  const button = event.target.closest("button[data-quest-action='toggle']");
  if (!button || !state.summary || !canEditQuests()) {
    return;
  }
  const quest = state.quests.find((item) => item.id === Number(button.dataset.questId));
  if (!quest) {
    return;
  }
  if (!isToday()) {
    openCorrection(quest);
    return;
  }

  const key = `quest:${quest.id}`;
  if (state.busy.has(key)) {
    return;
  }
  state.busy.add(key);
  renderQuests();
  try {
    if (quest.completed) {
      await api.incompleteQuest(quest.id);
      showToast(`${quest.habit_name} marked incomplete.`);
    } else {
      await api.completeQuest(quest.id);
      showToast(`Quest complete. +${formatXP(quest.completion_xp)} XP earned.`);
    }
    await refreshDashboard(state.selectedDate);
  } catch (error) {
    showToast(error.message || "Could not update this quest.", true);
  } finally {
    state.busy.delete(key);
    renderQuests();
  }
});

$("#correction-form").addEventListener("submit", async (event) => {
  event.preventDefault();
  const correction = state.pendingCorrection;
  const reason = $("#correction-reason").value.trim();
  if (!correction || !reason) {
    text("#correction-error", "Enter a reason before saving this correction.");
    $("#correction-error").hidden = false;
    return;
  }
  const button = $("#submit-correction");
  button.disabled = true;
  try {
    await api.correctQuest(correction.quest.id, correction.completed, reason);
    correctionDialog.close();
    showToast("Historical correction saved.");
    state.pendingCorrection = null;
    await refreshDashboard(state.selectedDate);
  } catch (error) {
    text("#correction-error", error.message || "Could not save this correction.");
    $("#correction-error").hidden = false;
    button.disabled = false;
  }
});

$("#cancel-correction").addEventListener("click", () => correctionDialog.close());

$("#finalize-day").addEventListener("click", () => {
  if (!$("#finalize-day").hidden && !$("#finalize-day").disabled) {
    openFinalizeConfirmation();
  }
});

$("#finalize-form").addEventListener("submit", async (event) => {
  event.preventDefault();
  if (!state.summary || isToday() || state.summary.finalized) {
    finalizeDialog.close();
    return;
  }
  const button = $("#confirm-finalize");
  button.disabled = true;
  state.busy.add("finalize");
  try {
    await api.finalizeDay(state.selectedDate);
    finalizeDialog.close();
    showToast("Day finalized. Penalties and the daily result are recorded.");
    await refreshDashboard(state.selectedDate);
  } catch (error) {
    text("#finalize-error", error.message || "Could not finalize this day.");
    $("#finalize-error").hidden = false;
    button.disabled = false;
  } finally {
    state.busy.delete("finalize");
  }
});

$("#cancel-finalize").addEventListener("click", () => finalizeDialog.close());

$("#reward-list").addEventListener("click", async (event) => {
  const button = event.target.closest("button[data-claim-reward]");
  if (!button) {
    return;
  }
  const rewardID = button.dataset.claimReward;
  const reward = state.rewards.find((item) => item.id === rewardID);
  const key = `reward:${rewardID}`;
  if (!reward || state.busy.has(key)) {
    return;
  }
  state.busy.add(key);
  renderRewards(state.rewards);
  try {
    await api.claimReward(rewardID);
    showToast(`Milestone claimed. +${formatXP(reward.reward_xp)} XP earned.`);
    await refreshDashboard(state.selectedDate);
  } catch (error) {
    showToast(error.message || "Could not claim this reward.", true);
  } finally {
    state.busy.delete(key);
    renderRewards(state.rewards);
  }
});

async function startDashboard() {
  const session = await api.authSession();
  setCSRFToken(session.csrf_token);
  text("#header-player-name", session.account.username);
  await refreshDashboard();
}

$("#logout").addEventListener("click", async () => {
  const button = $("#logout");
  button.disabled = true;
  try {
    await api.logout();
    window.location.replace("/login");
  } catch (error) {
    button.disabled = false;
    showToast(error.message || "Could not sign out.", true);
  }
});

void startDashboard().catch((error) => {
  showDashboardError(error.message || "Could not verify your session.");
});
