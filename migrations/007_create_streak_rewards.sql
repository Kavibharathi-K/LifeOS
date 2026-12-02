CREATE TABLE streak_milestone_config (
    milestone_days integer PRIMARY KEY CHECK (milestone_days > 0),
    reward_xp integer NOT NULL CHECK (reward_xp > 0)
);

CREATE TABLE streak_milestone_extensions (
    first_milestone_days integer PRIMARY KEY CHECK (first_milestone_days > 0),
    step_days integer NOT NULL CHECK (step_days > 0),
    first_reward_xp integer NOT NULL CHECK (first_reward_xp > 0),
    reward_increment_xp integer NOT NULL CHECK (reward_increment_xp > 0)
);

CREATE TABLE streak_reward_claims (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    player_id bigint NOT NULL,
    habit_id bigint NOT NULL,
    streak_instance_id bigint NOT NULL,
    milestone_days integer NOT NULL CHECK (milestone_days > 0),
    reward_xp bigint NOT NULL CHECK (reward_xp > 0),
    transaction_type text NOT NULL DEFAULT 'STREAK_REWARD'
        CHECK (transaction_type = 'STREAK_REWARD'),
    xp_transaction_id bigint NOT NULL UNIQUE,
    claimed_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (streak_instance_id, milestone_days),
    FOREIGN KEY (streak_instance_id, habit_id, player_id)
        REFERENCES streak_instances (id, habit_id, player_id) ON DELETE RESTRICT,
    FOREIGN KEY (
        xp_transaction_id,
        player_id,
        transaction_type,
        streak_instance_id,
        milestone_days,
        reward_xp
    )
        REFERENCES xp_transactions (
            id,
            player_id,
            transaction_type,
            streak_instance_id,
            streak_milestone_days,
            amount
        ) ON DELETE RESTRICT
);

CREATE INDEX streak_reward_claims_instance_idx
    ON streak_reward_claims (streak_instance_id, milestone_days);
