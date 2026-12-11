package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// AI/ML API Toolbox backend for the web_search tool.
// It is opt-in: the tool is only registered when web.aimlapiKey is set.

const (
	aimlapiToolboxHost   = "tools.aimlapi.com"
	aimlapiToolboxRunURL = "https://" + aimlapiToolboxHost + "/v1/tools/run"
	aimlapiWebSearchTool = "web/search"
)

type aimlapiSearchTool struct {
	http   *http.Client
	apiKey string
	runURL string
}

// NewAIMLAPISearchTool constructs the web_search tool backed by the AI/ML API
// Toolbox (https://tools.aimlapi.com). The API key is only ever sent to that host.
func NewAIMLAPISearchTool(apiKey string) *aimlapiSearchTool {
	return &aimlapiSearchTool{
		http:   &http.Client{Timeout: 60 * time.Second},
		apiKey: strings.TrimSpace(apiKey),
		runURL: aimlapiToolboxRunURL,
	}
}

// isAIMLAPIToolboxURL reports whether u points at the AI/ML API Toolbox host over HTTPS.
func isAIMLAPIToolboxURL(u *url.URL) bool {
	return u != nil && u.Scheme == "https" && strings.EqualFold(u.Hostname(), aimlapiToolboxHost) &&
		(u.Port() == "" || u.Port() == "443")
}

func (t *aimlapiSearchTool) Name() string { return "web_search" }

func (t *aimlapiSearchTool) JSONSchema() map[string]any {
	return map[string]any{
		"name":        t.Name(),
		"description": "Search the web via the AI/ML API Toolbox and return relevant pages with title, URL and snippet. Use for fact lookup and recent info.",
		"parameters": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query":           map[string]any{"type": "string", "description": "Search query"},
				"max_results":     map[string]any{"type": "integer", "minimum": 1, "maximum": 20, "default": 5},
				"include_domains": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Only return pages from these domains."},
			},
			"required": []string{"query"},
		},
	}
}

type aimlapiSearchResult struct {
	Title       string `json:"title"`
	URL         string `json:"url"`
	Snippet     string `json:"snippet,omitempty"`
	PublishedAt string `json:"published_at,omitempty"`
}

func (t *aimlapiSearchTool) Call(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Query          string   `json:"query"`
		MaxResults     int      `json:"max_results"`
		IncludeDomains []string `json:"include_domains"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	q := strings.TrimSpace(args.Query)
	if q == "" {
		return map[string]any{"ok": false, "error": "missing query"}, nil
	}
	if args.MaxResults <= 0 || args.MaxResults > 20 {
		args.MaxResults = 5
	}
	input := map[string]any{"query": q, "max_results": args.MaxResults}
	if len(args.IncludeDomains) > 0 {
		input["include_domains"] = args.IncludeDomains
	}
	results, err := t.run(ctx, input)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}, nil
	}
	return map[string]any{"ok": true, "results": results}, nil
}

func (t *aimlapiSearchTool) run(ctx context.Context, input map[string]any) ([]aimlapiSearchResult, error) {
	if t.apiKey == "" {
		return nil, errors.New("aimlapi: missing API key (web.aimlapiKey)")
	}
	target, err := url.Parse(t.runURL)
	if err != nil || !isAIMLAPIToolboxURL(target) {
		return nil, fmt.Errorf("aimlapi: refusing to send credentials to %q", t.runURL)
	}
	body, err := json.Marshal(map[string]any{"tool": aimlapiWebSearchTool, "input": input})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+t.apiKey)

	client := *t.http
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		// Never follow redirects: the key must not leave tools.aimlapi.com.
		return http.ErrUseLastResponse
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	payload, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var apiErr struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(payload, &apiErr) == nil && apiErr.Error.Message != "" {
			return nil, fmt.Errorf("aimlapi http %d: %s", resp.StatusCode, apiErr.Error.Message)
		}
		return nil, fmt.Errorf("aimlapi http %d", resp.StatusCode)
	}

	var run struct {
		Status  string `json:"status"`
		IsError bool   `json:"is_error"`
		Output  struct {
			Results []aimlapiSearchResult `json:"results"`
		} `json:"output"`
	}
	if err := json.Unmarshal(payload, &run); err != nil {
		return nil, err
	}
	if run.IsError || (run.Status != "" && run.Status != "completed") {
		return nil, fmt.Errorf("aimlapi run %s", run.Status)
	}
	return run.Output.Results, nil
}
