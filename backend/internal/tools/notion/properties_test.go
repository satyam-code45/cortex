package notion

import (
	"encoding/json"
	"testing"
)

// A database row keeps its record in properties and often has an empty body —
// a people list, a tracker. Reading only the title made such pages look empty,
// so Cortex answered "these pages contain nothing beyond their titles".
func TestPagePropertiesAreRead(t *testing.T) {
	var p page
	raw := `{"properties": {
		"Name":     {"type": "title", "title": [{"plain_text": "Shubham"}]},
		"Email":    {"type": "email", "email": "shubham@example.com"},
		"Role":     {"type": "select", "select": {"name": "Engineer"}},
		"Skills":   {"type": "multi_select", "multi_select": [{"name": "Go"}, {"name": "SQL"}]},
		"Joined":   {"type": "date", "date": {"start": "2025-06-01"}},
		"Notes":    {"type": "rich_text", "rich_text": [{"plain_text": "Leads payments"}]},
		"Age":      {"type": "number", "number": 24},
		"Active":   {"type": "checkbox", "checkbox": true},
		"Empty":    {"type": "rich_text", "rich_text": []},
		"Related":  {"type": "relation", "relation": [{"id": "abc"}]}
	}}`
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatal(err)
	}
	want := "- Active: true\n" +
		"- Age: 24\n" +
		"- Email: shubham@example.com\n" +
		"- Joined: 2025-06-01\n" +
		"- Notes: Leads payments\n" +
		"- Role: Engineer\n" +
		"- Skills: Go, SQL\n"
	if got := p.propertiesMarkdown(); got != want {
		t.Errorf("properties =\n%s\nwant\n%s", got, want)
	}
	if p.title() != "Shubham" {
		t.Errorf("title = %q", p.title())
	}
}
