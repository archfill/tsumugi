-- One row per Stop decision, to count how often we blocked and whether a
-- report followed.
CREATE TABLE stop_checks (
    id               TEXT PRIMARY KEY,
    session_id       TEXT NOT NULL REFERENCES sessions(id),
    created_at       TEXT NOT NULL,
    unreported_turns INTEGER NOT NULL,
    blocked          INTEGER NOT NULL CHECK (blocked IN (0, 1))
);
CREATE INDEX stop_checks_session ON stop_checks (session_id, id);

-- Hooks fill a turn's reply after the turn was inserted; keep the index in step.
CREATE TRIGGER turns_au AFTER UPDATE ON turns BEGIN
    DELETE FROM turns_fts WHERE rowid = old.rowid;
    INSERT INTO turns_fts (rowid, prompt, reply) VALUES (new.rowid, new.prompt, new.reply);
END;
