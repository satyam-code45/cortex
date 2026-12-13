package tools

import (
	"context"
	"time"
)

// Document is one indexable unit of source content. It lives here, not in
// internal/rag, so tool packages can crawl without importing the RAG layer.
type Document struct {
	// Source is the system it came from, e.g. "notion"; matches EvidenceItem.Source.
	Source string
	// ExternalID plus Source is the upsert key, so it must be a stable id.
	ExternalID string
	// Title is the human-readable label rendered in citations.
	Title string
	// URL points a reader at the original.
	URL string
	// Content is the plain text to chunk and embed.
	Content string
	// Metadata holds source-specific fields. Stored as jsonb, not embedded.
	Metadata map[string]any
	// Timestamp is when the source last changed it; nil when unknown.
	Timestamp *time.Time
}

// DocumentSource is a system that can be crawled for indexable content.
// FetchAll returns one slice: corpora are small and capped per source.
type DocumentSource interface {
	// Name is the source identifier, matching Document.Source.
	Name() string
	// FetchAll crawls the source.
	FetchAll(ctx context.Context) ([]Document, error)
}
