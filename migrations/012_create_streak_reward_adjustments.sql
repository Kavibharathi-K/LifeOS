ALTER TABLE streak_reward_claims
    ADD COLUMN reward_active boolean NOT NULL DEFAULT true;

CREATE TABLE streak_reward_adjustments (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    claim_id bigint NOT NULL REFERENCES streak_reward_claims (id) ON DELETE RESTRICT,
    correction_id bigint NOT NULL REFERENCES quest_corrections (id) ON DELETE RESTRICT,
    reward_was_active boolean NOT NULL,
    reward_is_active boolean NOT NULL,
    reason text NOT NULL CHECK (length(trim(reason)) BETWEEN 1 AND 500),
    xp_transaction_id bigint NOT NULL UNIQUE REFERENCES xp_transactions (id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK (reward_was_active <> reward_is_active),
    UNIQUE (claim_id, correction_id)
);

CREATE INDEX streak_reward_adjustments_correction_idx
    ON streak_reward_adjustments (correction_id, created_at DESC);
