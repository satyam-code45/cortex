package jira

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strings"
)

// Write permissions on a Jira site. A token can do whatever its account can, so
// this only checks the account has the permissions before writes are enabled.

// WritePermissions are the permission keys the write tools need; no deletion.
var WritePermissions = []string{
	"CREATE_ISSUES",
	"EDIT_ISSUES",
	"ADD_COMMENTS",
	"TRANSITION_ISSUES",
}

// mypermissionsResponse is the body of GET /rest/api/3/mypermissions.
type mypermissionsResponse struct {
	Permissions map[string]struct {
		HavePermission bool `json:"havePermission"`
	} `json:"permissions"`
}

// MyPermissions reports which of the requested permission keys the token's
// account holds. Without projectKey the answer is "anywhere on the site", since
// issue permissions are per project.
func (c *Client) MyPermissions(ctx context.Context, projectKey string, keys []string) (map[string]bool, error) {
	if len(keys) == 0 {
		return map[string]bool{}, nil
	}

	query := url.Values{}
	// Required: Jira returns 400 without an explicit permissions list.
	query.Set("permissions", strings.Join(keys, ","))
	if key := strings.TrimSpace(projectKey); key != "" {
		query.Set("projectKey", strings.ToUpper(key))
	}

	var resp mypermissionsResponse
	if err := c.get(ctx, "/rest/api/3/mypermissions", query, &resp); err != nil {
		return nil, fmt.Errorf("read permissions: %w", err)
	}

	held := make(map[string]bool, len(keys))
	for _, key := range keys {
		held[key] = resp.Permissions[key].HavePermission
	}
	return held, nil
}

// MissingWritePermissions returns the write permissions the account lacks,
// sorted, or an empty slice when it has them all.
func (c *Client) MissingWritePermissions(ctx context.Context, projectKey string) ([]string, error) {
	held, err := c.MyPermissions(ctx, projectKey, WritePermissions)
	if err != nil {
		return nil, err
	}
	missing := make([]string, 0, len(WritePermissions))
	for key, have := range held {
		if !have {
			missing = append(missing, key)
		}
	}
	sort.Strings(missing)
	return missing, nil
}
