CREATE TABLE players (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    display_name text NOT NULL CHECK (length(trim(display_name)) > 0),
    timezone text NOT NULL CHECK (length(trim(timezone)) > 0),
    is_default boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX players_one_default_idx
    ON players (is_default)
    WHERE is_default;
