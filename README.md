# LifeOS

LifeOS is a personal development RPG. It includes a dark-mode, responsive
dashboard backed by PostgreSQL and a versioned REST API for core gameplay,
finalization, streak rewards, and historical corrections. Accounts have
separate player profiles and data.

## Database migrations

The local `.env` file supplies `DATABASE_URL` to the Make targets. It is
gitignored so local database credentials are not committed. The connection
uses the `lifeos` schema to keep LifeOS tables separate from other applications
in the `Lifemetrics` database. Run:

```sh
make migrate
```

Migrations are embedded in the binary, applied in filename order, and recorded
in `schema_migrations`. Each migration and its tracking entry are committed in
one transaction. Seed data creates a default player in `Asia/Kolkata`, the 12
initial habits, level thresholds, and streak reward configuration.

Habit schedules use ISO weekdays (`1` = Monday, `7` = Sunday). A daily habit
has all seven schedule rows. Quest reward and penalty values are snapshots so
future habit configuration changes do not rewrite historical quests.

## Run the app

Create the first account before starting the app:

```sh
make bootstrap
```

This applies migrations and then prompts for the initial username and password
in the terminal without echoing the password. The default username is
`Kavibharathi`; press Enter to use it. The initial account adopts the existing
default player, preserving its habits, quests, XP, and history. Do not pass a
password as a command-line argument or commit it to a file.

After bootstrapping, start the app:

```sh
make start
```

The Make targets accept `DATABASE_URL` from the environment, overriding the
value in `.env`. New accounts can sign up from the login page after the first
account exists; each receives a separate player, default habits, and empty
history.

The dashboard and API are served together on port `8081` by default. Running
`make dashboard` binds to all interfaces; set `HTTP_ADDR` to bind a specific
address. Cookies are secure by default; the `make dashboard` local target
disables the Secure cookie flag for localhost HTTP only. Keep it enabled for
any HTTPS deployment.

## Logging

The server logs lifecycle events, authentication outcomes, unexpected errors,
and state-changing gameplay actions. It intentionally does not emit a log for
every API request. Authentication events and account changes use account IDs
rather than usernames. Passwords, session tokens, CSRF tokens, request bodies,
and correction reasons are never logged. The migration and bootstrap commands
also report their lifecycle and failures as structured logs.

Passwords are hashed with bcrypt; the app never stores the submitted
password. Sessions use random opaque tokens stored as hashes, HttpOnly,
SameSite cookies, expiration, and CSRF/origin checks on state-changing
requests. API data is scoped to the player owned by the authenticated account;
clients cannot select another user by supplying a user ID. Login and sign-up
attempts are rate-limited. Sign-up is open after the initial account is
bootstrapped. Email verification and password recovery are not currently
implemented, so use a unique password and keep account credentials private.
Dashboard assets are embedded in the Go binary; date labels use the local dates
returned by the API.
Quest completion updates the page without a full reload;
historical corrections require an audit reason, and finalization requires
explicit confirmation. The dashboard also includes habit configuration,
performance analytics, and an XP transaction history showing the 10 newest
entries with a **Show more** button for older transactions.

Implemented endpoints include:

- `GET /api/v1/auth/session`
- `POST /api/v1/auth/login` and `/api/v1/auth/register`
- `POST /api/v1/auth/logout`
- `GET /api/v1/player/profile`
- `GET /api/v1/player/xp-transactions?limit=50&before_id=...` (keyset pagination; limit defaults to 50 and is capped at 100)
- `GET /api/v1/streaks` and `GET /api/v1/streaks/{habit_id}`
- `GET /api/v1/streaks/rewards`
- `POST /api/v1/streaks/rewards/{id}/claim`
- `GET|POST /api/v1/habits`
- `PUT /api/v1/habits/{id}` and `PATCH /api/v1/habits/{id}/active`
- `GET /api/v1/quests/today` and `GET /api/v1/quests?date=YYYY-MM-DD`
- `PATCH /api/v1/quests/{id}/complete` and `/incomplete`
- `PATCH /api/v1/quests/{id}/correction`
- `GET /api/v1/quests/{id}/corrections`
- `GET /api/v1/summaries/today` and `GET /api/v1/summaries?date=YYYY-MM-DD`
- `POST /api/v1/summaries/{date}/finalize`
- `GET /api/v1/analytics/daily?from=YYYY-MM-DD&to=YYYY-MM-DD`
- `GET /api/v1/analytics/weekly?from=YYYY-MM-DD&to=YYYY-MM-DD`
- `GET /api/v1/analytics/monthly?from=YYYY-MM-DD&to=YYYY-MM-DD`
- `GET /api/v1/analytics/habits?from=YYYY-MM-DD&to=YYYY-MM-DD`

Quest and summary reads idempotently ensure scheduled quests exist. Quest
completion, its ledger entry, and the live daily summary update in one
transaction. Finalization requires `{"confirm":true}` and is allowed only for a
date before the player's local today. It locks the daily summary and applies
each incomplete quest's penalty exactly once. Historical corrections require a
reason and are limited to today and the previous two local dates. Corrections
preserve the original ledger, append compensating adjustments, recalculate
daily summaries and habit streaks, and reconcile claimed streak rewards if a
correction changes their eligibility.

Streak reads include current and best scheduled-opportunity streaks, the next
configured milestone, its reward, and progress toward it. Claimable rewards
are listed per valid streak instance; the reward `id` is the instance ID and
milestone day joined by a colon (for example `42:5`). Claiming is explicit and
atomic with its `STREAK_REWARD` XP ledger entry. A reward can be claimed once
per streak instance and milestone, while a later streak instance may earn the
same milestone again.

Analytics ranges are interpreted as player-local calendar dates and are
limited to 366 days. Daily results include every requested date; weekly periods
are Monday–Sunday and monthly periods use calendar months, clipped to the
requested range. Dashboard analytics controls use week-to-date (Monday
through today), month-to-date (the first through today), and a rolling 90-day
range. XP ledger activity is grouped by the player's configured
timezone. Earned XP nets quest-completion reversals and reward corrections
against earlier rewards, while the original ledger entries remain auditable.
Transaction history is ordered by ledger insertion ID and accepts the last
displayed transaction's ID as `before_id` to fetch the next page.

## Tests

Run unit tests with:

```sh
go test ./...
```

PostgreSQL integration tests are skipped unless `LIFEOS_TEST_DATABASE_URL` is
set to a disposable test database. They create and drop a uniquely named
temporary schema in that database; do not point this variable at production.
