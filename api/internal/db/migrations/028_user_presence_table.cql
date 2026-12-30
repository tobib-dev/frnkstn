CREATE TABLE IF NOT EXISTS user_presence (
    user_id UUID PRIMARY KEY,
    last_seen TIMESTAMP
) WITH default_time_to_live = 30;
