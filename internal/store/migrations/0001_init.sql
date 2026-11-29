CREATE TABLE agents (
    id         TEXT PRIMARY KEY,
    harness    TEXT NOT NULL,
    device     TEXT NOT NULL,
    token_hash TEXT NOT NULL UNIQUE,
    created_at TEXT NOT NULL,
    revoked_at TEXT
);

CREATE TABLE sessions (
    id         TEXT PRIMARY KEY,
    agent_id   TEXT NOT NULL REFERENCES agents(id),
    project    TEXT NOT NULL,
    started_at TEXT NOT NULL,
    UNIQUE (agent_id, id)
);

CREATE TABLE turns (
    id         TEXT PRIMARY KEY,
    session_id TEXT NOT NULL REFERENCES sessions(id),
    seq        INTEGER NOT NULL,
    prompt     TEXT NOT NULL,
    reply      TEXT NOT NULL,
    created_at TEXT NOT NULL,
    UNIQUE (session_id, seq)
);

CREATE TABLE tasks (
    id         TEXT PRIMARY KEY,
    project    TEXT NOT NULL,
    title      TEXT NOT NULL,
    status     TEXT NOT NULL CHECK (status IN ('in_progress', 'paused', 'done')),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE INDEX tasks_project_status ON tasks (project, status);

CREATE TABLE reports (
    id             TEXT PRIMARY KEY,
    task_id        TEXT NOT NULL REFERENCES tasks(id),
    session_id     TEXT NOT NULL REFERENCES sessions(id),
    agent_id       TEXT NOT NULL REFERENCES agents(id),
    created_at     TEXT NOT NULL,
    places         TEXT NOT NULL DEFAULT '[]',
    result         TEXT NOT NULL,
    background     TEXT NOT NULL DEFAULT '',
    decisions      TEXT NOT NULL DEFAULT '',
    remaining      TEXT NOT NULL,
    open_questions TEXT NOT NULL DEFAULT ''
);
CREATE INDEX reports_task ON reports (task_id, id);

CREATE VIRTUAL TABLE reports_fts USING fts5(
    result, background, decisions, remaining, open_questions, title,
    tokenize = 'trigram'
);

CREATE TRIGGER reports_ai AFTER INSERT ON reports BEGIN
    INSERT INTO reports_fts (rowid, result, background, decisions, remaining, open_questions, title)
    VALUES (new.rowid, new.result, new.background, new.decisions, new.remaining, new.open_questions,
            (SELECT title FROM tasks WHERE id = new.task_id));
END;

CREATE TRIGGER reports_ad AFTER DELETE ON reports BEGIN
    DELETE FROM reports_fts WHERE rowid = old.rowid;
END;

CREATE VIRTUAL TABLE turns_fts USING fts5(
    prompt, reply,
    tokenize = 'trigram'
);

CREATE TRIGGER turns_ai AFTER INSERT ON turns BEGIN
    INSERT INTO turns_fts (rowid, prompt, reply) VALUES (new.rowid, new.prompt, new.reply);
END;

CREATE TRIGGER turns_ad AFTER DELETE ON turns BEGIN
    DELETE FROM turns_fts WHERE rowid = old.rowid;
END;
