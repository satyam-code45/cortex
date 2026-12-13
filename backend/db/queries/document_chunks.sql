-- name: DeleteChunksByDocument :exec
DELETE FROM document_chunks WHERE document_id = $1;

-- name: InsertDocumentChunk :exec
-- Embedding passed as text and cast in SQL, so pgx needn't know the extension's dynamic OID.
INSERT INTO document_chunks (document_id, chunk_index, content, embedding)
VALUES ($1, $2, $3, (sqlc.arg(embedding)::text)::vector);

-- name: SearchDocumentChunks :many
-- <=> is cosine distance, so similarity = 1 - distance, ordered ascending.
-- The operator must match the index's vector_cosine_ops or the index is ignored.
SELECT c.id            AS chunk_id,
       c.chunk_index,
       c.content,
       d.id            AS document_id,
       d.source,
       d.external_id,
       d.title,
       d.url,
       d.metadata,
       d.source_timestamp,
       (1 - (c.embedding <=> (sqlc.arg(query_embedding)::text)::vector))::float8 AS similarity
FROM document_chunks c
         JOIN documents d ON d.id = c.document_id
WHERE sqlc.narg(source)::text IS NULL
   OR d.source = sqlc.narg(source)::text
ORDER BY c.embedding <=> (sqlc.arg(query_embedding)::text)::vector
LIMIT sqlc.arg(result_limit);
