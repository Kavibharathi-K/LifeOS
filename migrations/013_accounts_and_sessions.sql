CREATE TABLE user_accounts (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    username text NOT NULL,
    username_normalized text NOT NULL UNIQUE,
    password_hash text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK (length(username) BETWEEN 3 AND 32),
    CHECK (length(password_hash) > 0)
);

CREATE TABLE auth_sessions (
    token_hash bytea PRIMARY KEY CHECK (octet_length(token_hash) = 32),
    user_id bigint NOT NULL REFERENCES user_accounts (id) ON DELETE CASCADE,
    csrf_token text NOT NULL CHECK (length(csrf_token) >= 32),
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL
);

CREATE INDEX auth_sessions_user_expires_idx
    ON auth_sessions (user_id, expires_at);

ALTER TABLE players
    ADD COLUMN user_id bigint REFERENCES user_accounts (id) ON DELETE RESTRICT;

CREATE UNIQUE INDEX players_user_id_idx
    ON players (user_id)
    WHERE user_id IS NOT NULL;

CREATE FUNCTION create_player_for_account(
    account_id bigint,
    account_username text,
    account_timezone text
) RETURNS bigint
LANGUAGE plpgsql
AS $$
DECLARE
    new_player_id bigint;
BEGIN
    INSERT INTO players (user_id, display_name, timezone)
    VALUES (account_id, account_username, account_timezone)
    RETURNING id INTO new_player_id;

    WITH habit_seed (name, difficulty, completion_xp, miss_penalty, weekdays) AS (
        VALUES
            ('Badminton', 'Easy', 5, 2, ARRAY[1, 2, 3, 4, 5, 6, 7]::smallint[]),
            ('Weight Training', 'Medium', 10, 5, ARRAY[1, 2, 3, 5, 6]::smallint[]),
            ('10,000 Steps', 'Medium', 10, 5, ARRAY[1, 2, 3, 4, 5, 6, 7]::smallint[]),
            ('No Junk', 'Hard', 20, 10, ARRAY[1, 2, 3, 4, 5, 6, 7]::smallint[]),
            ('Read 5 Pages', 'Medium', 10, 5, ARRAY[1, 2, 3, 4, 5, 6, 7]::smallint[]),
            ('Meditate', 'Hard', 20, 10, ARRAY[1, 2, 3, 4, 5, 6, 7]::smallint[]),
            ('No TV During Meals', 'Hard', 20, 10, ARRAY[1, 2, 3, 4, 5, 6, 7]::smallint[]),
            ('LeetCode', 'Medium', 10, 5, ARRAY[1, 2, 3, 4, 5, 6, 7]::smallint[]),
            ('Learning', 'Medium', 10, 5, ARRAY[1, 2, 3, 4, 5, 6, 7]::smallint[]),
            ('Project', 'Hard', 20, 10, ARRAY[1, 2, 3, 4, 5, 6, 7]::smallint[]),
            ('Zen Mode', 'Hard', 20, 10, ARRAY[1, 2, 3, 4, 5, 6, 7]::smallint[]),
            ('No Reels', 'Hard', 20, 10, ARRAY[1, 2, 3, 4, 5, 6, 7]::smallint[])
    )
    INSERT INTO habits (
        player_id, name, difficulty, completion_xp, miss_penalty, start_date
    )
    SELECT
        new_player_id,
        name,
        difficulty,
        completion_xp,
        miss_penalty,
        (now() AT TIME ZONE account_timezone)::date
    FROM habit_seed;

    WITH habit_seed (name, weekdays) AS (
        VALUES
            ('Badminton', ARRAY[1, 2, 3, 4, 5, 6, 7]::smallint[]),
            ('Weight Training', ARRAY[1, 2, 3, 5, 6]::smallint[]),
            ('10,000 Steps', ARRAY[1, 2, 3, 4, 5, 6, 7]::smallint[]),
            ('No Junk', ARRAY[1, 2, 3, 4, 5, 6, 7]::smallint[]),
            ('Read 5 Pages', ARRAY[1, 2, 3, 4, 5, 6, 7]::smallint[]),
            ('Meditate', ARRAY[1, 2, 3, 4, 5, 6, 7]::smallint[]),
            ('No TV During Meals', ARRAY[1, 2, 3, 4, 5, 6, 7]::smallint[]),
            ('LeetCode', ARRAY[1, 2, 3, 4, 5, 6, 7]::smallint[]),
            ('Learning', ARRAY[1, 2, 3, 4, 5, 6, 7]::smallint[]),
            ('Project', ARRAY[1, 2, 3, 4, 5, 6, 7]::smallint[]),
            ('Zen Mode', ARRAY[1, 2, 3, 4, 5, 6, 7]::smallint[]),
            ('No Reels', ARRAY[1, 2, 3, 4, 5, 6, 7]::smallint[])
    )
    INSERT INTO habit_schedule_days (habit_id, iso_weekday)
    SELECT h.id, schedule.iso_weekday
    FROM habits h
    JOIN habit_seed seed ON seed.name = h.name
    CROSS JOIN LATERAL unnest(seed.weekdays) AS schedule(iso_weekday)
    WHERE h.player_id = new_player_id;

    RETURN new_player_id;
END;
$$;
