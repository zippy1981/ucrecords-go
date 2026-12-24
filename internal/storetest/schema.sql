-- Declarative schema for the published SQLite database (ucrecords.sqlite).
-- Applied with sqldef:  sqlite3def --file schema/ucrecords.sql data/ucrecords.sqlite
-- Then schema/lookups.sql is applied: it holds the static rows of the lookup tables.
-- Edit this file, never hand-run ALTERs. `make schema-plan` shows the diff first.
--
-- Keys. Every table has an INTEGER primary key, id. The natural key a tool looks things up by
-- (a sha256, a government slug, a meeting key, a chunk key, a model name) is UNIQUE.
--
-- Lookups. A column whose values come from a fixed set refers to a lookup table. A value that is
-- not known is the row with id -1 ('Unknown'), never NULL. Free text (titles, bodies, the OCR
-- engine name with its version) stays as text.

-- ---------------------------------------------------------------------------
-- Lookup tables. Their rows are static: schema/lookups.sql.
-- ---------------------------------------------------------------------------

CREATE TABLE government_type (
    id          INTEGER PRIMARY KEY,
    name        TEXT NOT NULL UNIQUE
);

CREATE TABLE platform (
    id          INTEGER PRIMARY KEY,
    name        TEXT NOT NULL UNIQUE      -- the sources.yaml platform, e.g. 'civicplus_agendacenter'
);

CREATE TABLE document_kind (
    id          INTEGER PRIMARY KEY,
    name        TEXT NOT NULL UNIQUE      -- agenda | minutes | attachment | resolution | ordinance | video | other
);

CREATE TABLE text_source (
    id          INTEGER PRIMARY KEY,
    name        TEXT NOT NULL UNIQUE      -- text_layer | ocr | html | mixed
);

CREATE TABLE meeting_type (
    id          INTEGER PRIMARY KEY,
    name        TEXT NOT NULL UNIQUE      -- Official | Workshop | Conference | ... (ucrecords.meetings)
);

-- ---------------------------------------------------------------------------
-- Governments, meetings and documents.
-- ---------------------------------------------------------------------------

CREATE TABLE governments (
    id                  INTEGER PRIMARY KEY,
    slug                TEXT NOT NULL UNIQUE,   -- sources.yaml id, e.g. 'cranford'
    name                TEXT NOT NULL,
    government_type_id  INTEGER NOT NULL REFERENCES government_type(id),
    platform_id         INTEGER NOT NULL REFERENCES platform(id),
    status              TEXT NOT NULL,          -- sources.yaml: working | pending
    index_url           TEXT,                   -- the page the adapter lists from
    verify              INTEGER NOT NULL DEFAULT 0 CHECK (verify IN (0, 1)),  -- 1 = inferred, check it
    notes               TEXT                    -- free text from sources.yaml
);

-- One row per meeting: the agenda, the minutes and the attachments that belong to it together.
-- meeting_key is built by ucrecords.meetings.meeting_id_for; the rule is written down there.
CREATE TABLE meetings (
    id              INTEGER PRIMARY KEY,
    meeting_key     TEXT NOT NULL UNIQUE,   -- '<government>:<body-slug>:<date>[:<platform key>]'
    government_id   INTEGER NOT NULL REFERENCES governments(id),
    body            TEXT NOT NULL,
    meeting_date    TEXT NOT NULL,          -- ISO 8601 date
    meeting_type_id INTEGER NOT NULL REFERENCES meeting_type(id),
    platform_key    TEXT                    -- the source's own meeting id; NULL when the source gives none
);

CREATE INDEX meetings_government_date ON meetings (government_id, meeting_date);

CREATE TABLE documents (
    id              INTEGER PRIMARY KEY,
    sha256          TEXT NOT NULL UNIQUE,   -- content address; raw file at data/raw/<sha[:2]>/<sha>.<ext>
    ext             TEXT NOT NULL,          -- the file suffix from the source, e.g. pdf, html, bin
    bytes           INTEGER NOT NULL,
    government_id   INTEGER NOT NULL REFERENCES governments(id),
    body            TEXT NOT NULL,          -- e.g. 'Township Committee', 'Board of County Commissioners'
    kind_id         INTEGER NOT NULL REFERENCES document_kind(id),
    meeting_date    TEXT,                   -- ISO 8601 date, nullable when unknown
    title           TEXT,
    source_url      TEXT NOT NULL,
    fetched_at      TEXT NOT NULL,          -- ISO 8601 UTC
    page_count      INTEGER,
    text_source_id  INTEGER NOT NULL REFERENCES text_source(id),   -- -1 until extracted
    posted_at       TEXT,                   -- when the source listed it as posted; local time, ISO 8601, NULL if unknown
    meeting_id      INTEGER REFERENCES meetings(id),   -- NULL when the document has no meeting date
    parent_kind_id  INTEGER NOT NULL REFERENCES document_kind(id),  -- for an attachment: agenda or minutes; -1 otherwise
    source_json     TEXT                    -- JSON of every manifest field collected for this document
);

CREATE INDEX documents_government_date ON documents (government_id, meeting_date);
CREATE INDEX documents_meeting ON documents (meeting_id);

-- Readers use these views: they show the lookup names, not the ids.
CREATE VIEW document_info AS
SELECT
    d.id,
    d.sha256,
    g.slug          AS government_id,
    d.body,
    k.name          AS kind,
    d.ext,
    d.bytes,
    d.meeting_date,
    d.title,
    d.source_url,
    d.fetched_at,
    d.page_count,
    t.name          AS text_source,
    d.posted_at,
    m.meeting_key   AS meeting_id,
    pk.name         AS parent_kind,
    d.source_json
FROM documents d
JOIN governments g     ON g.id = d.government_id
JOIN document_kind k   ON k.id = d.kind_id
JOIN text_source t     ON t.id = d.text_source_id
JOIN document_kind pk  ON pk.id = d.parent_kind_id
LEFT JOIN meetings m   ON m.id = d.meeting_id;

-- What a meeting has. Derived from documents, so it is never stored twice.
CREATE VIEW meeting_status AS
SELECT
    m.meeting_key   AS meeting_id,
    g.slug          AS government_id,
    m.body,
    m.meeting_date,
    mt.name         AS meeting_type,
    m.platform_key,
    SUM(k.name = 'agenda')     AS agenda_count,
    SUM(k.name = 'minutes')    AS minutes_count,
    SUM(k.name = 'attachment') AS attachment_count,
    MIN(CASE WHEN k.name = 'agenda' THEN d.posted_at END)  AS agenda_posted_at,
    MIN(CASE WHEN k.name = 'minutes' THEN d.posted_at END) AS minutes_posted_at
FROM meetings m
JOIN governments g    ON g.id = m.government_id
JOIN meeting_type mt  ON mt.id = m.meeting_type_id
LEFT JOIN documents d ON d.meeting_id = m.id
LEFT JOIN document_kind k ON k.id = d.kind_id
GROUP BY m.id;

-- ---------------------------------------------------------------------------
-- Pages and their full-text index.
-- ---------------------------------------------------------------------------

CREATE TABLE pages (
    id              INTEGER PRIMARY KEY,
    document_id     INTEGER NOT NULL REFERENCES documents(id),
    page_no         INTEGER NOT NULL,       -- 1-based
    page_text       TEXT NOT NULL,          -- address-scrubbed derived text
    text_source_id  INTEGER NOT NULL REFERENCES text_source(id),   -- -1 when the source does not say
    ocr_engine      TEXT,                   -- e.g. 'ocrmypdf-tesseract; ocrmypdf 16.13.0; tesseract 5.3.0'; NULL for a text layer
    UNIQUE (document_id, page_no)
);

-- Full-text index over pages. Kept in sync by the serve stage (rebuild on each release).
CREATE VIRTUAL TABLE pages_fts USING fts5 (
    page_text,
    content = 'pages',
    content_rowid = 'id',
    tokenize = 'porter unicode61'
);

-- ---------------------------------------------------------------------------
-- Chunks and embeddings.
-- Vectors are stored as int8, 1,024 to a row, in chunk_vector_blocks (docs/adr/0006). The
-- float32 vectors are published in data/embeddings/*.parquet. There is no sqlite-vec index:
-- ucr reads the blocks in pure Go (it cannot load extensions).
-- ---------------------------------------------------------------------------

-- One chunking: its size, overlap and header rule. A chunk set is stored once; every embedding run
-- that uses it reads the same chunks. The rules are in ucrecords.chunksets.
CREATE TABLE chunk_sets (
    id              INTEGER PRIMARY KEY,
    name            TEXT NOT NULL UNIQUE,   -- e.g. 'nomic-1200', 'minilm-256'
    target_chars    INTEGER NOT NULL,       -- stored text per chunk, header and body together
    overlap_chars   INTEGER NOT NULL,
    header          TEXT NOT NULL,          -- the header rule: 'none' or 'meeting'
    split           TEXT NOT NULL,          -- where a chunk may end: 'space' or 'turn-sentence-space'
    chunker_version INTEGER NOT NULL
);

CREATE TABLE embedding_runs (
    id            INTEGER PRIMARY KEY,
    model         TEXT NOT NULL UNIQUE,     -- pinned name from config.toml, e.g. 'nomic-embed-text:v1.5'
    chunk_set_id  INTEGER NOT NULL REFERENCES chunk_sets(id),
    dimensions    INTEGER NOT NULL,
    doc_prefix    TEXT NOT NULL,
    query_prefix  TEXT NOT NULL
);

CREATE TABLE chunks (
    id              INTEGER PRIMARY KEY,
    chunk_set_id    INTEGER NOT NULL REFERENCES chunk_sets(id),
    chunk_key       TEXT NOT NULL,          -- '<sha256>:<chunk_no zero-padded>', unique within a set
    document_id     INTEGER NOT NULL REFERENCES documents(id),
    chunk_no        INTEGER NOT NULL,
    page_start      INTEGER NOT NULL,
    page_end        INTEGER NOT NULL,
    char_start      INTEGER NOT NULL,       -- offsets into the scrubbed document text
    char_end        INTEGER NOT NULL,
    chunk_text      TEXT NOT NULL,          -- the header and the body, exactly as embedded
    UNIQUE (chunk_set_id, chunk_key)
);

CREATE INDEX chunks_document ON chunks (document_id);
CREATE INDEX chunks_set ON chunks (chunk_set_id);
-- ask and search filter documents by kind and by meeting date. Measured on a copy of the published
-- database (282,876 chunks): with these two indexes a vector search filtered to minutes is 1.5x
-- faster, and one filtered by a date range is about 10% faster. Keyword search does not use them.
CREATE INDEX documents_kind ON documents (kind_id);
CREATE INDEX documents_date ON documents (meeting_date);

-- The schema version (schema/VERSION) as this database records it. user_version holds the major
-- version; the minor is here, so a minor change does not change user_version and older readers keep
-- working. serve writes the one row.
CREATE TABLE schema_info (
    id      INTEGER PRIMARY KEY CHECK (id = 1),
    major   INTEGER NOT NULL,
    minor   INTEGER NOT NULL
);

-- The model that made the vectors, and how to check it. One row per build that had embeddings.
-- digest: Ollama's digest for the tag on the machine that embedded. canary_vector: the vector of
-- CANARY_TEXT from that model, so any server can be compared with it (ucrecords verify-embeddings).
CREATE TABLE embedding_models (
    id             INTEGER PRIMARY KEY,
    model          TEXT NOT NULL UNIQUE,    -- e.g. 'nomic-embed-text:v1.5'
    digest         TEXT,                    -- null when the server did not report one
    ollama_version TEXT,
    dimensions     INTEGER NOT NULL,
    embedded_at    TEXT NOT NULL,           -- when the embeddings were made (the model's vintage)
    chunks         INTEGER NOT NULL,        -- vectors in this build
    canary_text    TEXT NOT NULL,
    canary_vector  BLOB                     -- float32 little-endian; null when the canary failed
);

-- One embedding run's vectors, up to 1,024 to a row, in chunk-id order. Vector i of a block is
-- chunk_ids[i]; its values are int8 and value = int8 * scales[i], where the scale is the vector's
-- largest absolute value / 127 (0 for a zero vector). Cosine similarity does not depend on the
-- scale, so a search can rank by the int8 values alone. See src/ucrecords/vectors.py.
CREATE TABLE chunk_vector_blocks (
    id                  INTEGER PRIMARY KEY,
    embedding_run_id    INTEGER NOT NULL REFERENCES embedding_runs(id),
    block_no            INTEGER NOT NULL,   -- 0, 1, 2, ... within the run
    vectors             INTEGER NOT NULL,   -- vectors in the block, 1 to 1,024
    chunk_ids           BLOB NOT NULL,      -- one little-endian int64 chunks.id per vector
    scales              BLOB NOT NULL,      -- one little-endian float32 per vector
    embeddings          BLOB NOT NULL,      -- vectors x dimensions int8 values, vector after vector
    UNIQUE (embedding_run_id, block_no)
);

CREATE VIRTUAL TABLE chunks_fts USING fts5 (
    chunk_text,
    content = 'chunks',
    content_rowid = 'id',
    tokenize = 'porter unicode61'
);
