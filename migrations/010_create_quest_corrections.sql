CREATE TABLE quest_corrections (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    player_id bigint NOT NULL,
    quest_id bigint NOT NULL,
    original_completed boolean NOT NULL,
    corrected_completed boolean NOT NULL,
    reason text NOT NULL CHECK (length(trim(reason)) BETWEEN 1 AND 500),
    completion_xp_delta bigint NOT NULL,
    penalty_xp_delta bigint NOT NULL,
    xp_delta bigint GENERATED ALWAYS AS (completion_xp_delta + penalty_xp_delta) STORED,
    xp_transaction_id bigint UNIQUE REFERENCES xp_transactions (id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK (original_completed <> corrected_completed),
    FOREIGN KEY (quest_id, player_id)
        REFERENCES daily_quests (id, player_id) ON DELETE RESTRICT
);

CREATE INDEX quest_corrections_player_created_idx
    ON quest_corrections (player_id, created_at DESC, id DESC);

CREATE INDEX quest_corrections_quest_created_idx
    ON quest_corrections (quest_id, created_at DESC, id DESC);
