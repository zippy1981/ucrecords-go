-- Copied from union-county-records/schema/ucrecords.sql. Keep in sync with the Python pipeline.
-- Declarative schema for the published SQLite database (ucrecords.sqlite).
-- Applied with sqldef:  sqlite3def --file schema/ucrecords.sql data/ucrecords.sqlite
-- Edit this file, never hand-run ALTERs. `make schema-plan` shows the diff first.

CREATE TABLE governments (
    id          TEXT PRIMARY KEY,         -- matches sources.yaml id, e.g. 'cranford'
    name        TEXT NOT NULL,
    type        TEXT NOT NULL,            -- county | city | town | township | borough
    platform    TEXT NOT NULL
);

CREATE TABLE documents (
    sha256          TEXT PRIMARY KEY,     -- content address; raw file at data/raw/<sha[:2]>/<sha>.<ext>
    ext             TEXT NOT NULL,
    bytes           INTEGER NOT NULL,
    government_id   TEXT NOT NULL REFERENCES governments(id),
    body            TEXT NOT NULL,        -- e.g. 'Township Committee', 'Board of County Commissioners'
    kind            TEXT NOT NULL,        -- agenda | minutes | resolution | ordinance | video | other
    meeting_date    TEXT,                 -- ISO 8601 date, nullable when unknown
    title           TEXT,
    source_url      TEXT NOT NULL,
    fetched_at      TEXT NOT NULL,        -- ISO 8601 UTC
    page_count      INTEGER,
    text_source     TEXT,                 -- 'text_layer' | 'ocr' | NULL until extracted
    posted_at       TEXT,                 -- when the source listed it as posted; local time, ISO 8601, NULL if unknown
    source_json     TEXT                  -- JSON of every manifest field collected for this document
);

CREATE INDEX documents_government_date ON documents (government_id, meeting_date);

CREATE TABLE pages (
    document_sha256 TEXT NOT NULL REFERENCES documents(sha256),
    page_no         INTEGER NOT NULL,     -- 1-based
    page_text       TEXT NOT NULL,        -- address-scrubbed derived text
    text_source     TEXT NOT NULL,        -- 'text_layer' | 'ocr'
    ocr_engine      TEXT,                 -- e.g. 'tesseract 5.3.0' or NULL for text layer
    PRIMARY KEY (document_sha256, page_no)
);

-- Full-text index over pages. Kept in sync by the serve stage (rebuild on each release).
CREATE VIRTUAL TABLE pages_fts USING fts5 (
    page_text,
    content = 'pages',
    content_rowid = 'rowid',
    tokenize = 'porter unicode61'
);

-- ---------------------------------------------------------------------------
-- Phase 1: chunks and embeddings.
-- Vectors are stored here as float32 BLOBs (sqldef cannot load extensions).
-- The serve stage also builds a derived sqlite-vec index (vec0 table
-- chunk_vectors) after loading the extension. That index is not declared here.
-- ---------------------------------------------------------------------------

CREATE TABLE embedding_runs (
    model         TEXT PRIMARY KEY,       -- pinned name from config.toml, e.g. 'nomic-embed-text:v1.5'
    dimensions    INTEGER NOT NULL,
    doc_prefix    TEXT NOT NULL,
    query_prefix  TEXT NOT NULL
);

CREATE TABLE chunks (
    id              TEXT PRIMARY KEY,     -- '<sha256>:<chunk_no zero-padded>'
    document_sha256 TEXT NOT NULL REFERENCES documents(sha256),
    chunk_no        INTEGER NOT NULL,
    page_start      INTEGER NOT NULL,
    page_end        INTEGER NOT NULL,
    char_start      INTEGER NOT NULL,     -- offsets into the scrubbed document text
    char_end        INTEGER NOT NULL,
    chunk_text      TEXT NOT NULL
);

CREATE INDEX chunks_document ON chunks (document_sha256);

-- The model that made the vectors, and how to check it. One row per build that had embeddings.
-- digest: Ollama's digest for the tag on the machine that embedded. canary_vector: the vector of
-- CANARY_TEXT from that model, so any server can be compared with it (ucrecords verify-embeddings).
CREATE TABLE embedding_models (
    model          TEXT PRIMARY KEY,      -- e.g. 'nomic-embed-text:v1.5'
    digest         TEXT,                  -- null when the server did not report one
    ollama_version TEXT,
    dimensions     INTEGER NOT NULL,
    embedded_at    TEXT NOT NULL,         -- when the embeddings were made (the model's vintage)
    chunks         INTEGER NOT NULL,      -- vectors in this build
    canary_text    TEXT NOT NULL,
    canary_vector  BLOB                   -- float32 little-endian; null when the canary failed
);

CREATE TABLE chunk_embeddings (
    chunk_id   TEXT NOT NULL REFERENCES chunks(id),
    model      TEXT NOT NULL REFERENCES embedding_runs(model),
    embedding  BLOB NOT NULL,             -- float32 little-endian, dimensions from embedding_runs
    PRIMARY KEY (chunk_id, model)
);

CREATE VIRTUAL TABLE chunks_fts USING fts5 (
    chunk_text,
    content = 'chunks',
    content_rowid = 'rowid',
    tokenize = 'porter unicode61'
);
