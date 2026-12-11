package catalog

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Client struct {
	baseURL    string
	token      string
	leadToken  string
	adminToken string
	http       *http.Client
}

func NewClient(baseURL, token, leadToken, adminToken string) *Client {
	return &Client{
		baseURL:    strings.TrimRight(baseURL, "/"),
		token:      token,
		leadToken:  leadToken,
		adminToken: adminToken,
		http:       &http.Client{Timeout: 15 * time.Second},
	}
}

func (c *Client) doJSON(ctx context.Context, method, path string, body any, lead bool) (int, []byte, error) {
	var bodyReader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		bodyReader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return 0, nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if lead && c.leadToken != "" {
		req.Header.Set("X-Lead-Token", c.leadToken)
	}
	if lead && c.adminToken != "" {
		req.Header.Set("X-Admin-Token", c.adminToken)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, raw, nil
}

func (c *Client) PublishRelease(ctx context.Context, req PublishRequest) (*Release, error) {
	status, raw, err := c.doJSON(ctx, http.MethodPost, "/api/v1/catalog/releases", req, true)
	if err != nil {
		return nil, err
	}
	if status != http.StatusCreated && status != http.StatusOK {
		return nil, fmt.Errorf("publish release failed (%d): %s", status, strings.TrimSpace(string(raw)))
	}
	var rel Release
	if err := json.Unmarshal(raw, &rel); err != nil {
		return nil, err
	}
	return &rel, nil
}

func (c *Client) PromoteRelease(ctx context.Context, req PromoteRequest) (*Release, error) {
	status, raw, err := c.doJSON(ctx, http.MethodPost, "/api/v1/catalog/promote", req, true)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("promote release failed (%d): %s", status, strings.TrimSpace(string(raw)))
	}
	var rel Release
	if err := json.Unmarshal(raw, &rel); err != nil {
		return nil, err
	}
	return &rel, nil
}

func (c *Client) ListReleases(ctx context.Context, ipName, stateFilter, version string) ([]Release, error) {
	q := url.Values{}
	if ipName != "" {
		q.Set("ip", ipName)
	}
	if stateFilter != "" {
		q.Set("state", stateFilter)
	}
	if version != "" {
		q.Set("version", version)
	}
	path := "/api/v1/catalog"
	if enc := q.Encode(); enc != "" {
		path += "?" + enc
	}
	status, raw, err := c.doJSON(ctx, http.MethodGet, path, nil, false)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("list catalog failed (%d): %s", status, strings.TrimSpace(string(raw)))
	}
	var payload struct {
		Releases []Release `json:"releases"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	return payload.Releases, nil
}

func (c *Client) GetRelease(ctx context.Context, ipName, version string) (*Release, error) {
	releases, err := c.ListReleases(ctx, ipName, "", version)
	if err != nil {
		return nil, err
	}
	for _, r := range releases {
		if r.IPName == ipName && r.Version == version {
			cp := r
			return &cp, nil
		}
	}
	return nil, nil
}

func (c *Client) RegisterProjectDeps(ctx context.Context, req RegisterDepsRequest) error {
	status, raw, err := c.doJSON(ctx, http.MethodPost, "/api/v1/where-used/register", req, true)
	if err != nil {
		return err
	}
	if status != http.StatusOK && status != http.StatusCreated {
		return fmt.Errorf("register project deps failed (%d): %s", status, strings.TrimSpace(string(raw)))
	}
	return nil
}

func (c *Client) WhereUsed(ctx context.Context, ipName, version string) ([]ProjectDep, error) {
	q := url.Values{}
	if ipName != "" {
		q.Set("ip", ipName)
	}
	if version != "" {
		q.Set("version", version)
	}
	path := "/api/v1/where-used"
	if enc := q.Encode(); enc != "" {
		path += "?" + enc
	}
	status, raw, err := c.doJSON(ctx, http.MethodGet, path, nil, false)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("where-used query failed (%d): %s", status, strings.TrimSpace(string(raw)))
	}
	var payload struct {
		Dependencies []ProjectDep `json:"dependencies"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	return payload.Dependencies, nil
}
