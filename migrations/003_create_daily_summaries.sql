CREATE TABLE daily_summaries (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    player_id bigint NOT NULL REFERENCES players (id) ON DELETE RESTRICT,
    summary_date date NOT NULL,
    scheduled_count integer NOT NULL DEFAULT 0 CHECK (scheduled_count >= 0),
    completed_count integer NOT NULL DEFAULT 0 CHECK (completed_count >= 0),
    missed_count integer NOT NULL DEFAULT 0 CHECK (missed_count >= 0),
    earned_xp bigint NOT NULL DEFAULT 0 CHECK (earned_xp >= 0),
    pending_penalty_xp bigint NOT NULL DEFAULT 0 CHECK (pending_penalty_xp >= 0),
    applied_penalty_xp bigint NOT NULL DEFAULT 0 CHECK (applied_penalty_xp >= 0),
    net_xp bigint GENERATED ALWAYS AS (earned_xp - applied_penalty_xp) STORED,
    completion_rate numeric(5, 2) GENERATED ALWAYS AS (
        CASE
            WHEN scheduled_count = 0 THEN 0::numeric
            ELSE round(completed_count * 100.0 / scheduled_count, 2)
        END
    ) STORED,
    finalized_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (player_id, summary_date),
    UNIQUE (player_id, summary_date, id),
    CHECK (completed_count <= scheduled_count),
    CHECK (
        (finalized_at IS NULL AND missed_count = 0 AND applied_penalty_xp = 0)
        OR
        (finalized_at IS NOT NULL
            AND pending_penalty_xp = 0
            AND missed_count = scheduled_count - completed_count)
    )
);

CREATE INDEX daily_summaries_player_date_idx
    ON daily_summaries (player_id, summary_date DESC);
