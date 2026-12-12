CREATE TABLE IF NOT EXISTS editor_users (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL,
    team TEXT NOT NULL,
    attachment TEXT NOT NULL DEFAULT '',
    deleted_at TIMESTAMP
);

INSERT INTO editor_users (id, name, team)
VALUES (1, 'Ada Lovelace', 'Engineering'),
       (2, 'Grace Hopper', 'Research'),
       (3, 'Katherine Johnson', 'Research')
ON CONFLICT(id) DO NOTHING;
