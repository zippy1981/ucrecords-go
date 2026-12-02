-- Copied from union-county-records schema/lookups.sql (refactor/integer-keys).
-- Static rows for the lookup tables of ucrecords.sqlite. Applied after the schema on every build
-- (ucrecords.lookups). Every lookup table has the row -1 'Unknown': a document or meeting whose
-- value is not known refers to -1, never to NULL.
--
-- Add a value here before a document, page or meeting can use it; a build stops on a value that
-- is not listed. Ids are fixed: never renumber a row that a release has used.
--
-- The platform list comes from sources.yaml (every government's platform), and the government
-- type list too. Check both when a new government or platform is added.

INSERT INTO government_type (id, name) VALUES
    (-1, 'Unknown'),
    (1, 'borough'),
    (2, 'city'),
    (3, 'county'),
    (4, 'town'),
    (5, 'township')
ON CONFLICT (id) DO UPDATE SET name = excluded.name;

INSERT INTO platform (id, name) VALUES
    (-1, 'Unknown'),
    (1, 'civicplus_agendacenter'),
    (2, 'civicplus_documentcenter'),
    (3, 'custom'),
    (4, 'ecode360_docs'),
    (5, 'eggzack'),
    (6, 'govoffice'),
    (7, 'joomla'),
    (8, 'revize'),
    (9, 'umbraco'),
    (10, 'weebly'),
    (11, 'wordpress')
ON CONFLICT (id) DO UPDATE SET name = excluded.name;

INSERT INTO document_kind (id, name) VALUES
    (-1, 'Unknown'),
    (1, 'agenda'),
    (2, 'minutes'),
    (3, 'attachment'),
    (4, 'resolution'),
    (5, 'ordinance'),
    (6, 'video'),
    (7, 'other')
ON CONFLICT (id) DO UPDATE SET name = excluded.name;

INSERT INTO text_source (id, name) VALUES
    (-1, 'Unknown'),
    (1, 'text_layer'),
    (2, 'ocr'),
    (3, 'html'),
    (4, 'mixed')
ON CONFLICT (id) DO UPDATE SET name = excluded.name;

INSERT INTO meeting_type (id, name) VALUES
    (-1, 'Unknown'),
    (1, 'Official'),
    (2, 'Workshop'),
    (3, 'Conference'),
    (4, 'Special'),
    (5, 'Reorganization'),
    (6, 'Regular'),
    (7, 'Executive'),
    (8, 'Closed Session')
ON CONFLICT (id) DO UPDATE SET name = excluded.name;

