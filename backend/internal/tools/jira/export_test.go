package jira

// Test-only access to scopedJQL so the fuzz target skips the HTTP round trip.

// ExportScopedJQL exposes (*Client).scopedJQL to the external test package.
func ExportScopedJQL(c *Client, jql string) (string, error) { return c.scopedJQL(jql) }
