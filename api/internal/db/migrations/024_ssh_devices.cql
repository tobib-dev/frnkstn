CREATE TABLE IF NOT EXISTS frnkstn.ssh_devices (
    fingerprint TEXT PRIMARY KEY,
    user_id TIMEUUID
);

ALTER TABLE frnkstn.sessions ADD ssh_fingerprint TEXT;
