package notion

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"strings"

	"cortex/internal/tools"
)

// The indexing crawl lives here, not in internal/rag, so it shares the tools'
// page reading and the indexed copy matches what the agent reads.

// IndexMaxPages is the default ceiling on one crawl when no cap is given.
const IndexMaxPages = 400

// Source adapts a Client to the indexing pipeline.
type Source struct {
	client *Client
	// limit caps how many pages one crawl reads.
	limit  int
	logger *slog.Logger
}

var _ tools.DocumentSource = (*Source)(nil)

// NewSource builds the indexing source. limit <= 0 uses IndexMaxPages.
func NewSource(c *Client, limit int, logger *slog.Logger) *Source {
	if limit <= 0 {
		limit = IndexMaxPages
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Source{client: c, limit: limit, logger: logger}
}

func (s *Source) Name() string { return sourceNotion }

// FetchAll crawls every page the integration can see, most recently edited
// first, so a crawl cut off by the limit keeps the newest pages. Unreadable
// pages are skipped rather than failing the crawl.
func (s *Source) FetchAll(ctx context.Context) ([]tools.Document, error) {
	pages, err := s.client.searchPages(ctx, "", s.limit)
	if err != nil {
		return nil, fmt.Errorf("notion: list pages for indexing: %w", err)
	}

	documents := make([]tools.Document, 0, len(pages))
	for _, p := range pages {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		blocks, truncated, err := s.client.fetchBlocks(ctx, p.ID, maxBlockDepth)
		if err != nil {
			s.logger.Warn("notion: skipping a page that could not be read for indexing",
				"page_id", p.ID, "error", err)
			continue
		}

		body := BlocksToMarkdown(blocks)
		if strings.TrimSpace(body) == "" && p.title() == "" {
			continue
		}

		var b strings.Builder
		fmt.Fprintf(&b, "# %s\n\n", p.title())
		b.WriteString(body)

		metadata := map[string]any{
			"last_edited_time": p.LastEditedTime,
			"created_time":     p.CreatedTime,
		}
		if truncated {
			// Flag cut-off pages so the index shows they continue.
			metadata["truncated"] = true
		}

		documents = append(documents, tools.Document{
			Source:     sourceNotion,
			ExternalID: p.ID,
			Title:      p.title(),
			URL:        pageURL(p),
			Content:    b.String(),
			Metadata:   metadata,
			Timestamp:  parseNotionTime(p.LastEditedTime),
		})
	}
	return documents, nil
}

// pageURL falls back to the canonical URL form when search omits it.
func pageURL(p page) string {
	if p.URL != "" {
		return p.URL
	}
	return "https://www.notion.so/" + url.PathEscape(strings.ReplaceAll(p.ID, "-", ""))
}
