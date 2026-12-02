CREATE TABLE level_config (
    level integer PRIMARY KEY CHECK (level > 0),
    required_xp bigint NOT NULL UNIQUE CHECK (required_xp >= 0),
    rank text NOT NULL CHECK (length(trim(rank)) > 0)
);
