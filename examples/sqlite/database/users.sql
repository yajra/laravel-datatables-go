CREATE TABLE IF NOT EXISTS users (
    id INT NOT NULL PRIMARY KEY,
    name TEXT NOT NULL
);

INSERT INTO users (id, name)
VALUES
    (3, 'Grace Hopper'),
    (1, 'Ada Lovelace'),
    (2, 'Alan Turing'),
    (4, 'Émilie du Châtelet')
ON CONFLICT(id) DO NOTHING;

WITH RECURSIVE ids(id) AS (
    VALUES (5)
    UNION ALL
    SELECT id + 1 FROM ids WHERE id < 100000
)
INSERT OR IGNORE INTO users (id, name)
SELECT id, printf('User %05d', id) FROM ids;
