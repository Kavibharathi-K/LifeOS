ALTER TABLE streak_instances
    ADD COLUMN is_valid boolean NOT NULL DEFAULT true;

DROP INDEX streak_instances_one_open_per_habit_idx;

CREATE UNIQUE INDEX streak_instances_one_open_per_habit_idx
    ON streak_instances (habit_id)
    WHERE end_date IS NULL AND is_valid;
