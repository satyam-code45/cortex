-- name: InsertCitation :one
INSERT INTO citations (agent_run_id, evidence_id, marker, claim_text)
VALUES ($1, $2, $3, $4)
RETURNING *;

-- name: ListCitationsByRun :many
SELECT c.id,
       c.marker,
       c.claim_text,
       c.created_at,
       e.id  AS evidence_id,
       e.seq AS evidence_seq,
       e.source,
       e.external_id,
       e.title,
       e.url,
       e.snippet,
       e.source_timestamp
FROM citations c
         JOIN evidence e ON e.id = c.evidence_id
WHERE c.agent_run_id = $1
-- Numeric marker order ([2] before [10]), not evidence.seq discovery order.
ORDER BY nullif(regexp_replace(c.marker, '\D', '', 'g'), '')::int NULLS LAST, c.marker;
