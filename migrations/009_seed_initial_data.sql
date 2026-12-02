INSERT INTO players (display_name, timezone, is_default)
VALUES ('Player', 'Asia/Kolkata', true)
ON CONFLICT (is_default) WHERE is_default
DO NOTHING;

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
),
inserted_habits AS (
    INSERT INTO habits (
        player_id,
        name,
        difficulty,
        completion_xp,
        miss_penalty,
        start_date
    )
    SELECT
        p.id,
        h.name,
        h.difficulty,
        h.completion_xp,
        h.miss_penalty,
        (now() AT TIME ZONE p.timezone)::date
    FROM players p
    CROSS JOIN habit_seed h
    WHERE p.is_default
    ON CONFLICT (player_id, name) DO NOTHING
    RETURNING id, player_id, name
)
INSERT INTO habit_schedule_days (habit_id, iso_weekday)
SELECT h.id, schedule.weekday
FROM inserted_habits h
JOIN habit_seed seed ON seed.name = h.name
CROSS JOIN LATERAL unnest(seed.weekdays) AS schedule(weekday)
ON CONFLICT (habit_id, iso_weekday) DO NOTHING;

INSERT INTO habit_schedule_days (habit_id, iso_weekday)
SELECT h.id, schedule.iso_weekday::smallint
FROM habits h
JOIN players p ON p.id = h.player_id AND p.is_default
CROSS JOIN LATERAL generate_series(1, 7) AS schedule(iso_weekday)
WHERE h.name <> 'Weight Training'
  AND h.name IN (
      'Badminton', '10,000 Steps', 'No Junk', 'Read 5 Pages', 'Meditate',
      'No TV During Meals', 'LeetCode', 'Learning', 'Project', 'Zen Mode',
      'No Reels'
  )
ON CONFLICT (habit_id, iso_weekday) DO NOTHING;

INSERT INTO habit_schedule_days (habit_id, iso_weekday)
SELECT h.id, schedule.iso_weekday
FROM habits h
JOIN players p ON p.id = h.player_id AND p.is_default
CROSS JOIN LATERAL unnest(ARRAY[1, 2, 3, 5, 6]::smallint[]) AS schedule(iso_weekday)
WHERE h.name = 'Weight Training'
ON CONFLICT (habit_id, iso_weekday) DO NOTHING;

INSERT INTO level_config (level, required_xp, rank)
VALUES
    (1, 0, 'Beginner'),
    (2, 300, 'Apprentice'),
    (3, 750, 'Disciplined'),
    (4, 1500, 'Consistent'),
    (5, 3000, 'Warrior'),
    (6, 5000, 'Elite'),
    (7, 8000, 'Master'),
    (8, 12000, 'Legend'),
    (9, 18000, 'Champion'),
    (10, 25000, 'Grandmaster')
ON CONFLICT (level) DO NOTHING;

INSERT INTO streak_milestone_config (milestone_days, reward_xp)
VALUES
    (3, 10),
    (5, 15),
    (7, 25),
    (10, 40),
    (12, 55),
    (15, 75),
    (20, 100),
    (25, 130),
    (30, 165),
    (35, 205),
    (40, 250),
    (45, 300),
    (50, 350),
    (55, 400),
    (60, 450)
ON CONFLICT (milestone_days) DO NOTHING;

INSERT INTO streak_milestone_extensions (
    first_milestone_days,
    step_days,
    first_reward_xp,
    reward_increment_xp
)
VALUES (65, 5, 500, 50)
ON CONFLICT (first_milestone_days) DO NOTHING;
