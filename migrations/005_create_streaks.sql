CREATE TABLE streak_instances (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    player_id bigint NOT NULL,
    habit_id bigint NOT NULL,
    start_date date NOT NULL,
    end_date date,
    length integer NOT NULL CHECK (length > 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (end_date IS NULL OR end_date >= start_date),
    UNIQUE (habit_id, start_date),
    UNIQUE (id, habit_id, player_id),
    FOREIGN KEY (habit_id, player_id)
        REFERENCES habits (id, player_id) ON DELETE RESTRICT
);

CREATE UNIQUE INDEX streak_instances_one_open_per_habit_idx
    ON streak_instances (habit_id)
    WHERE end_date IS NULL;

CREATE INDEX streak_instances_habit_start_idx
    ON streak_instances (habit_id, start_date DESC);

CREATE TABLE habit_streaks (
    habit_id bigint PRIMARY KEY,
    player_id bigint NOT NULL,
    current_streak integer NOT NULL DEFAULT 0 CHECK (current_streak >= 0),
    best_streak integer NOT NULL DEFAULT 0 CHECK (best_streak >= current_streak),
    current_instance_id bigint,
    updated_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (habit_id, player_id)
        REFERENCES habits (id, player_id) ON DELETE RESTRICT,
    FOREIGN KEY (current_instance_id, habit_id, player_id)
        REFERENCES streak_instances (id, habit_id, player_id) ON DELETE RESTRICT,
    CHECK (
        (current_streak = 0 AND current_instance_id IS NULL)
        OR
        (current_streak > 0 AND current_instance_id IS NOT NULL)
    )
);

CREATE INDEX habit_streaks_player_idx
    ON habit_streaks (player_id, habit_id);
