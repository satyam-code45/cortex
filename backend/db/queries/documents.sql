-- name: GetDocumentBySourceExternalID :one
SELECT * FROM documents
WHERE source = $1 AND external_id = $2;

-- name: UpsertDocument :one
-- Only called when content_hash changed; the indexer skips unchanged docs.
INSERT INTO documents (source, external_id, title, url, content, metadata,
                       content_hash, source_timestamp)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (source, external_id) DO UPDATE
    SET title            = excluded.title,
        url              = excluded.url,
        content          = excluded.content,
        metadata         = excluded.metadata,
        content_hash     = excluded.content_hash,
        source_timestamp = excluded.source_timestamp,
        updated_at       = now()
RETURNING *;

-- name: ListDocuments :many
-- NULL disables a filter. ILIKE is enough at this corpus size; snippets are cut in Go.
SELECT id, source, external_id, title, url, content, source_timestamp, updated_at
FROM documents
WHERE (sqlc.narg('source')::text IS NULL OR source = sqlc.narg('source')::text)
  AND (sqlc.narg('query')::text IS NULL
       OR title ILIKE '%' || sqlc.narg('query')::text || '%'
       OR content ILIKE '%' || sqlc.narg('query')::text || '%')
ORDER BY source_timestamp DESC NULLS LAST, id
LIMIT sqlc.arg('limit_') OFFSET sqlc.arg('offset_');

-- name: CountDocumentsFiltered :many
-- Same filters as ListDocuments so tab counts match the list.
SELECT source, count(*) AS count
FROM documents
WHERE (sqlc.narg('source')::text IS NULL OR source = sqlc.narg('source')::text)
  AND (sqlc.narg('query')::text IS NULL
       OR title ILIKE '%' || sqlc.narg('query')::text || '%'
       OR content ILIKE '%' || sqlc.narg('query')::text || '%')
GROUP BY source;

-- name: SourceLastIndexed :many
-- Last content change per source; "last refreshed" comes from River jobs instead.
SELECT source, max(updated_at)::timestamptz AS last_indexed
FROM documents
GROUP BY source;

-- name: GetDocumentByID :one
SELECT * FROM documents WHERE id = $1;

-- name: CountDocumentsBySource :one
SELECT count(*) FROM documents WHERE source = $1;

-- name: CountDocuments :one
-- Lets the agent tell an empty index from a query that matched nothing.
SELECT count(*) FROM documents;
