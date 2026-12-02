let csrfToken = "";

export function setCSRFToken(value) {
  csrfToken = value;
}

async function request(path, options = {}) {
  const headers = new Headers(options.headers);
  const method = options.method || "GET";
  if (options.body !== undefined) {
    headers.set("Content-Type", "application/json");
  }
  if (!["GET", "HEAD", "OPTIONS"].includes(method.toUpperCase()) && csrfToken) {
    headers.set("X-CSRF-Token", csrfToken);
  }
  const response = await fetch(path, {
    ...options,
    method,
    headers,
    credentials: "same-origin",
  });
  const payload = await response.json();
  if (!response.ok) {
    if (response.status === 401) {
      window.location.replace("/login");
    }
    throw new Error(payload?.error?.message || `Request failed (${response.status})`);
  }
  return payload.data;
}

function jsonRequest(method, body) {
  return { method, body: JSON.stringify(body) };
}

export const api = {
  authSession: () => request("/api/v1/auth/session"),
  logout: () => request("/api/v1/auth/logout", { method: "POST" }),
  profile: () => request("/api/v1/player/profile"),
  habits: () => request("/api/v1/habits"),
  transactions: (limit = 50, beforeID = 0) => {
    const query = new URLSearchParams({ limit: String(limit) });
    if (beforeID > 0) {
      query.set("before_id", String(beforeID));
    }
    return request(`/api/v1/player/xp-transactions?${query}`);
  },
  todayQuests: () => request("/api/v1/quests/today"),
  quests: (date) => request(`/api/v1/quests?date=${encodeURIComponent(date)}`),
  todaySummary: () => request("/api/v1/summaries/today"),
  summary: (date) => request(`/api/v1/summaries?date=${encodeURIComponent(date)}`),
  streaks: () => request("/api/v1/streaks"),
  rewards: () => request("/api/v1/streaks/rewards"),
  dailyAnalytics: (from, to) => request(`/api/v1/analytics/daily?${dateRangeQuery(from, to)}`),
  weeklyAnalytics: (from, to) => request(`/api/v1/analytics/weekly?${dateRangeQuery(from, to)}`),
  monthlyAnalytics: (from, to) => request(`/api/v1/analytics/monthly?${dateRangeQuery(from, to)}`),
  habitAnalytics: (from, to) => request(`/api/v1/analytics/habits?${dateRangeQuery(from, to)}`),
  createHabit: (habit) => request("/api/v1/habits", jsonRequest("POST", habit)),
  updateHabit: (id, habit) => request(`/api/v1/habits/${id}`, jsonRequest("PUT", habit)),
  setHabitActive: (id, active) => request(
    `/api/v1/habits/${id}/active`,
    jsonRequest("PATCH", { active }),
  ),
  completeQuest: (id) => request(`/api/v1/quests/${id}/complete`, { method: "PATCH" }),
  incompleteQuest: (id) => request(`/api/v1/quests/${id}/incomplete`, { method: "PATCH" }),
  correctQuest: (id, completed, reason) => request(
    `/api/v1/quests/${id}/correction`,
    jsonRequest("PATCH", { completed, reason }),
  ),
  finalizeDay: (date) => request(
    `/api/v1/summaries/${encodeURIComponent(date)}/finalize`,
    jsonRequest("POST", { confirm: true }),
  ),
  claimReward: (id) => request(
    `/api/v1/streaks/rewards/${encodeURIComponent(id)}/claim`,
    { method: "POST" },
  ),
};

function dateRangeQuery(from, to) {
  const query = new URLSearchParams({ from, to });
  return query.toString();
}
