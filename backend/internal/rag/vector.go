package rag

import (
	"strconv"
	"strings"
)

// formatVector renders an embedding in pgvector's text form, e.g. "[0.1,-0.2]".
// Vectors are sent as text and cast in SQL (db/queries/document_chunks.sql) to
// avoid registering pgvector's binary codec. 'f', -1 is the shortest
// round-tripping form.
func formatVector(values []float32) string {
	var b strings.Builder
	b.Grow(len(values) * 12)
	b.WriteByte('[')
	for i, v := range values {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.FormatFloat(float64(v), 'f', -1, 32))
	}
	b.WriteByte(']')
	return b.String()
}
