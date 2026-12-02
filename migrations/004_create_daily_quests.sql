CREATE TABLE daily_quests (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    player_id bigint NOT NULL,
    habit_id bigint NOT NULL,
    quest_date date NOT NULL,
    completion_xp integer NOT NULL CHECK (completion_xp >= 0),
    miss_penalty integer NOT NULL CHECK (miss_penalty >= 0),
    completed_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (habit_id, quest_date),
    UNIQUE (id, player_id),
    FOREIGN KEY (habit_id, player_id)
        REFERENCES habits (id, player_id) ON DELETE RESTRICT,
    FOREIGN KEY (player_id, quest_date)
        REFERENCES daily_summaries (player_id, summary_date) ON DELETE RESTRICT
);

CREATE INDEX daily_quests_player_date_idx
    ON daily_quests (player_id, quest_date DESC);

CREATE INDEX daily_quests_habit_date_idx
    ON daily_quests (habit_id, quest_date DESC);
