CREATE TABLE habits (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    player_id bigint NOT NULL REFERENCES players (id) ON DELETE RESTRICT,
    name text NOT NULL CHECK (length(trim(name)) > 0),
    difficulty text NOT NULL CHECK (difficulty IN ('Easy', 'Medium', 'Hard')),
    completion_xp integer NOT NULL CHECK (completion_xp >= 0),
    miss_penalty integer NOT NULL CHECK (miss_penalty >= 0),
    active boolean NOT NULL DEFAULT true,
    start_date date NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (id, player_id),
    UNIQUE (player_id, name)
);

CREATE INDEX habits_player_active_idx
    ON habits (player_id, active, start_date);

CREATE TABLE habit_schedule_days (
    habit_id bigint NOT NULL REFERENCES habits (id) ON DELETE CASCADE,
    iso_weekday smallint NOT NULL CHECK (iso_weekday BETWEEN 1 AND 7),
    PRIMARY KEY (habit_id, iso_weekday)
);
