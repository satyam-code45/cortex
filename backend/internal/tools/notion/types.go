package notion

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"cortex/internal/tools"
)

// Notion REST response shapes, narrowed to the fields Crossread reads. An
// undeclared field never reaches the model.

// richText is one span of Notion rich text. PlainText already renders
// mentions and equations, so those variants are not modelled.
type richText struct {
	Type        string `json:"type"`
	PlainText   string `json:"plain_text"`
	Href        string `json:"href"`
	Annotations struct {
		Bold          bool `json:"bold"`
		Italic        bool `json:"italic"`
		Strikethrough bool `json:"strikethrough"`
		Code          bool `json:"code"`
	} `json:"annotations"`
}

// textContent is the block payload shared by every text-bearing block type.
type textContent struct {
	RichText []richText `json:"rich_text"`
	// Checked is set on to_do blocks.
	Checked bool `json:"checked"`
	// Language is set on code blocks.
	Language string `json:"language"`
	// Title is set on child_page blocks.
	Title string `json:"title"`
}

// block is one Notion block. The payload lives under a key named for the
// block's own type, so it is decoded from the raw map rather than a fixed field.
type block struct {
	Object      string `json:"object"`
	ID          string `json:"id"`
	Type        string `json:"type"`
	HasChildren bool   `json:"has_children"`

	// Content is the type-named payload, populated by UnmarshalJSON.
	Content textContent `json:"-"`
	// Children are fetched separately and attached by the caller.
	Children []block `json:"-"`
}

type blockListResponse struct {
	Results    []block `json:"results"`
	NextCursor string  `json:"next_cursor"`
	HasMore    bool    `json:"has_more"`
}

type page struct {
	Object         string                  `json:"object"`
	ID             string                  `json:"id"`
	URL            string                  `json:"url"`
	CreatedTime    string                  `json:"created_time"`
	LastEditedTime string                  `json:"last_edited_time"`
	InTrash        bool                    `json:"in_trash"`
	Properties     map[string]pageProperty `json:"properties"`
	Parent         struct {
		Type   string `json:"type"`
		PageID string `json:"page_id"`
	} `json:"parent"`
}

// pageProperty is one property of a page. Database rows often keep the whole
// record in properties, so the common types are read.
type pageProperty struct {
	Type        string     `json:"type"`
	Title       []richText `json:"title"`
	RichText    []richText `json:"rich_text"`
	Number      *float64   `json:"number"`
	Select      *named     `json:"select"`
	Status      *named     `json:"status"`
	MultiSelect []named    `json:"multi_select"`
	Date        *struct {
		Start string `json:"start"`
		End   string `json:"end"`
	} `json:"date"`
	Email       string  `json:"email"`
	PhoneNumber string  `json:"phone_number"`
	URL         string  `json:"url"`
	Checkbox    *bool   `json:"checkbox"`
	People      []named `json:"people"`
	Formula     *struct {
		Type    string   `json:"type"`
		String  string   `json:"string"`
		Number  *float64 `json:"number"`
		Boolean *bool    `json:"boolean"`
	} `json:"formula"`
}

// named is anything Notion identifies by a name: a select option, a status, a person.
type named struct {
	Name string `json:"name"`
}

// text renders a property's value as one line, or "" when it is empty or of a
// type not worth the tokens (relations and rollups are ids, files are links).
func (p pageProperty) text() string {
	num := func(f *float64) string {
		if f == nil {
			return ""
		}
		return strconv.FormatFloat(*f, 'f', -1, 64)
	}
	names := func(ns []named) string {
		out := make([]string, 0, len(ns))
		for _, n := range ns {
			if n.Name != "" {
				out = append(out, n.Name)
			}
		}
		return strings.Join(out, ", ")
	}
	switch p.Type {
	case "rich_text":
		return flattenPlain(p.RichText)
	case "number":
		return num(p.Number)
	case "select":
		if p.Select != nil {
			return p.Select.Name
		}
	case "status":
		if p.Status != nil {
			return p.Status.Name
		}
	case "multi_select":
		return names(p.MultiSelect)
	case "people":
		return names(p.People)
	case "date":
		if p.Date != nil && p.Date.End != "" {
			return p.Date.Start + " → " + p.Date.End
		} else if p.Date != nil {
			return p.Date.Start
		}
	case "email":
		return p.Email
	case "phone_number":
		return p.PhoneNumber
	case "url":
		return p.URL
	case "checkbox":
		if p.Checkbox != nil {
			return strconv.FormatBool(*p.Checkbox)
		}
	case "formula":
		if f := p.Formula; f != nil {
			switch f.Type {
			case "string":
				return f.String
			case "number":
				return num(f.Number)
			case "boolean":
				if f.Boolean != nil {
					return strconv.FormatBool(*f.Boolean)
				}
			}
		}
	}
	return ""
}

// propertiesMarkdown lists a page's non-empty properties other than the title,
// sorted by name so the same page always reads the same way.
func (p *page) propertiesMarkdown() string {
	keys := make([]string, 0, len(p.Properties))
	for k, prop := range p.Properties {
		if prop.Type != "title" && prop.text() != "" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&b, "- %s: %s\n", k, p.Properties[k].text())
	}
	return b.String()
}

type searchResponse struct {
	Results    []page `json:"results"`
	NextCursor string `json:"next_cursor"`
	HasMore    bool   `json:"has_more"`
}

// title returns the page's title, or "(untitled)" so citations always have a
// label.
func (p *page) title() string {
	for _, prop := range p.Properties {
		if prop.Type != "title" {
			continue
		}
		if text := flattenPlain(prop.Title); text != "" {
			return text
		}
	}
	return "(untitled)"
}

// flattenPlain concatenates rich text without formatting, for titles.
func flattenPlain(spans []richText) string {
	var b strings.Builder
	for _, span := range spans {
		b.WriteString(span.PlainText)
	}
	return strings.TrimSpace(b.String())
}

// idPattern matches a Notion object id: a UUID with or without dashes. Ids go
// into request paths, so they are validated, not just escaped.
var idPattern = regexp.MustCompile(`^[0-9a-fA-F]{32}$|^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// normalizeID validates a page or block id and renders it in dashed form, so
// the agent loop's dedupe key sees one spelling.
func normalizeID(id string) (string, error) {
	trimmed := strings.TrimSpace(id)

	// Accept a pasted Notion URL. Strip a title slug only when the part after
	// the last dash is a 32-hex id, or a dashed UUID would lose all but its last group.
	if idx := strings.LastIndex(trimmed, "/"); idx >= 0 {
		trimmed = trimmed[idx+1:]
	}
	trimmed = strings.TrimSuffix(trimmed, "?pvs=4")
	if !idPattern.MatchString(trimmed) {
		if idx := strings.LastIndex(trimmed, "-"); idx >= 0 {
			if candidate := trimmed[idx+1:]; idPattern.MatchString(candidate) {
				trimmed = candidate
			}
		}
	}

	if !idPattern.MatchString(trimmed) {
		// ErrInvalidArgument stops the loop retrying.
		return "", fmt.Errorf("%q is not a valid Notion page id; expected a UUID like "+
			"3c34fab1-2b9b-80d6-8cfb-c64d5b8cebe0, which notion_search returns for every result: %w",
			id, tools.ErrInvalidArgument)
	}

	compact := strings.ToLower(strings.ReplaceAll(trimmed, "-", ""))
	return fmt.Sprintf("%s-%s-%s-%s-%s",
		compact[0:8], compact[8:12], compact[12:16], compact[16:20], compact[20:32]), nil
}

// parseNotionTime parses an ISO-8601 timestamp, returning nil (not the zero
// time) when it is absent or unparseable.
func parseNotionTime(value string) *time.Time {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return nil
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02"} {
		if parsed, err := time.Parse(layout, trimmed); err == nil {
			return &parsed
		}
	}
	return nil
}

// formatDate renders a Notion timestamp as a bare date. Unparseable values are
// returned as is.
func formatDate(value string) string {
	if strings.TrimSpace(value) == "" {
		return "unknown"
	}
	if parsed := parseNotionTime(value); parsed != nil {
		return parsed.Format("2006-01-02")
	}
	return value
}

// snippet shortens text for an EvidenceItem.
func snippet(text string) string { return tools.Snippet(text) }
