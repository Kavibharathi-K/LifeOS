CREATE TABLE xp_transactions (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    player_id bigint NOT NULL REFERENCES players (id) ON DELETE RESTRICT,
    transaction_type text NOT NULL CHECK (
        transaction_type IN (
            'QUEST_COMPLETION',
            'QUEST_PENALTY',
            'STREAK_REWARD',
            'CORRECTION_ADJUSTMENT',
            'ADMIN_ADJUSTMENT'
        )
    ),
    amount bigint NOT NULL CHECK (amount <> 0),
    quest_id bigint,
    habit_id bigint,
    streak_instance_id bigint,
    streak_milestone_days integer,
    related_date date,
    description text NOT NULL CHECK (length(trim(description)) > 0),
    idempotency_key text NOT NULL UNIQUE CHECK (length(trim(idempotency_key)) > 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (quest_id, player_id)
        REFERENCES daily_quests (id, player_id) ON DELETE RESTRICT,
    FOREIGN KEY (habit_id, player_id)
        REFERENCES habits (id, player_id) ON DELETE RESTRICT,
    FOREIGN KEY (streak_instance_id, habit_id, player_id)
        REFERENCES streak_instances (id, habit_id, player_id) ON DELETE RESTRICT,
    UNIQUE (id, player_id, transaction_type, streak_instance_id, streak_milestone_days, amount),
    CHECK (
        (transaction_type = 'QUEST_COMPLETION'
            AND amount > 0 AND quest_id IS NOT NULL AND habit_id IS NOT NULL)
        OR
        (transaction_type = 'QUEST_PENALTY'
            AND amount < 0 AND quest_id IS NOT NULL AND habit_id IS NOT NULL)
        OR
        (transaction_type = 'STREAK_REWARD'
            AND amount > 0 AND habit_id IS NOT NULL AND streak_instance_id IS NOT NULL
            AND streak_milestone_days IS NOT NULL)
        OR
        transaction_type IN ('CORRECTION_ADJUSTMENT', 'ADMIN_ADJUSTMENT')
    )
);

CREATE INDEX xp_transactions_player_created_idx
    ON xp_transactions (player_id, created_at DESC, id DESC);

CREATE INDEX xp_transactions_player_date_idx
    ON xp_transactions (player_id, related_date DESC)
    WHERE related_date IS NOT NULL;
