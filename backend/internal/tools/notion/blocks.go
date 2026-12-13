package notion

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Notion blocks to markdown. Content must never vanish silently: an unknown
// block type renders as a visible marker instead of nothing.

// UnmarshalJSON decodes a block, lifting the type-named payload (e.g.
// .paragraph or .heading_2) into Content.
func (b *block) UnmarshalJSON(data []byte) error {
	type blockAlias block // avoids recursing into this method
	var alias blockAlias
	if err := json.Unmarshal(data, &alias); err != nil {
		return err
	}
	*b = block(alias)

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if payload, ok := fields[b.Type]; ok {
		// A payload that doesn't fit textContent still renders, without text.
		_ = json.Unmarshal(payload, &b.Content)
	}
	return nil
}

// BlocksToMarkdown renders a block tree as markdown, children indented under
// their parent.
func BlocksToMarkdown(blocks []block) string {
	var b strings.Builder
	renderBlocks(&b, blocks, "")
	return strings.TrimSpace(collapseBlankLines(b.String()))
}

// renderBlocks writes a sibling list. Numbering resets on any non-numbered
// block so separate lists each start at 1.
func renderBlocks(b *strings.Builder, blocks []block, indent string) {
	number := 0
	for _, blk := range blocks {
		if blk.Type == "numbered_list_item" {
			number++
		} else {
			number = 0
		}
		renderBlock(b, blk, indent, number)
	}
}

func renderBlock(b *strings.Builder, blk block, indent string, number int) {
	text := renderRichText(blk.Content.RichText)

	switch blk.Type {
	case "paragraph":
		if strings.TrimSpace(text) != "" {
			writeLines(b, indent, text)
		}
	case "heading_1":
		writeLines(b, indent, "# "+text)
	case "heading_2":
		writeLines(b, indent, "## "+text)
	case "heading_3":
		writeLines(b, indent, "### "+text)
	case "bulleted_list_item", "toggle":
		writeLines(b, indent, "- "+text)
	case "numbered_list_item":
		writeLines(b, indent, fmt.Sprintf("%d. %s", max(number, 1), text))
	case "to_do":
		mark := " "
		if blk.Content.Checked {
			mark = "x"
		}
		writeLines(b, indent, fmt.Sprintf("- [%s] %s", mark, text))
	case "quote":
		writeLines(b, indent, "> "+text)
	case "callout":
		// Callouts render as quotes; the box and emoji carry no content.
		writeLines(b, indent, "> "+text)
	case "code":
		language := blk.Content.Language
		writeLines(b, indent, "```"+language)
		writeLines(b, indent, text)
		writeLines(b, indent, "```")
	case "divider":
		writeLines(b, indent, "---")
	case "child_page":
		// The id lets the agent open sub-pages with notion_get_page.
		writeLines(b, indent, fmt.Sprintf("- [sub-page] %s (id: %s)", blk.Content.Title, blk.ID))
	default:
		writeLines(b, indent, fmt.Sprintf("[unsupported block: %s]", blk.Type))
	}

	if len(blk.Children) > 0 {
		renderBlocks(b, blk.Children, indent+"  ")
	}
}

// writeLines indents every line so multi-line text stays nested.
func writeLines(b *strings.Builder, indent, text string) {
	for _, line := range strings.Split(text, "\n") {
		b.WriteString(indent)
		b.WriteString(line)
		b.WriteString("\n")
	}
}

// renderRichText renders a rich-text run as markdown, keeping annotations.
func renderRichText(spans []richText) string {
	var b strings.Builder
	for _, span := range spans {
		text := span.PlainText
		if text == "" {
			continue
		}
		// Move whitespace outside the markers: "**bold **text" renders wrong,
		// and Notion often leaves trailing spaces inside annotated spans.
		leading := text[:len(text)-len(strings.TrimLeft(text, " \t"))]
		trailing := text[len(strings.TrimRight(text, " \t")):]
		core := strings.TrimSpace(text)
		if core == "" {
			b.WriteString(text)
			continue
		}

		annotations := span.Annotations
		if annotations.Code {
			core = "`" + core + "`"
		}
		if annotations.Bold {
			core = "**" + core + "**"
		}
		if annotations.Italic {
			core = "*" + core + "*"
		}
		if annotations.Strikethrough {
			core = "~~" + core + "~~"
		}
		if span.Href != "" {
			core = "[" + core + "](" + span.Href + ")"
		}
		b.WriteString(leading)
		b.WriteString(core)
		b.WriteString(trailing)
	}
	return b.String()
}

// collapseBlankLines squeezes runs of blank lines (Notion spacer paragraphs)
// to one.
func collapseBlankLines(text string) string {
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	blank := false
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			if blank {
				continue
			}
			blank = true
		} else {
			blank = false
		}
		out = append(out, strings.TrimRight(line, " \t"))
	}
	return strings.Join(out, "\n")
}
