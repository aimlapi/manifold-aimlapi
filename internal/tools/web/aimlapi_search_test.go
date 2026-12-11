package web

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type recordedRequest struct {
	URL    string
	Host   string
	Auth   string
	Body   string
	Method string
}

// newRecordingTool returns a tool whose HTTP transport records every outgoing
// request and answers with respond, so no real network traffic happens.
func newRecordingTool(respond func(*http.Request) *http.Response) (*aimlapiSearchTool, *[]recordedRequest) {
	var mu sync.Mutex
	seen := []recordedRequest{}
	tool := NewAIMLAPISearchTool("test-key")
	tool.http = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var body string
		if r.Body != nil {
			b, _ := io.ReadAll(r.Body)
			body = string(b)
		}
		mu.Lock()
		seen = append(seen, recordedRequest{URL: r.URL.String(), Host: r.URL.Hostname(), Auth: r.Header.Get("Authorization"), Body: body, Method: r.Method})
		mu.Unlock()
		resp := respond(r)
		resp.Request = r
		return resp, nil
	})}
	return tool, &seen
}

func jsonResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestAIMLAPISearchSendsKeyToToolboxAndParsesResults(t *testing.T) {
	tool, seen := newRecordingTool(func(*http.Request) *http.Response {
		return jsonResponse(201, `{"tool":"web/search","status":"completed","is_error":false,"output":{"results":[{"url":"https://go.dev/doc","title":" Go docs ","snippet":"Docs"}]}}`)
	})
	out, err := tool.Call(context.Background(), json.RawMessage(`{"query":"golang","max_results":2,"include_domains":["go.dev"]}`))
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if len(*seen) != 1 {
		t.Fatalf("expected one request, got %d", len(*seen))
	}
	req := (*seen)[0]
	if req.Method != http.MethodPost || req.URL != "https://tools.aimlapi.com/v1/tools/run" {
		t.Fatalf("unexpected request %s %s", req.Method, req.URL)
	}
	if req.Auth != "Bearer test-key" {
		t.Fatalf("expected bearer auth, got %q", req.Auth)
	}
	var body struct {
		Tool  string         `json:"tool"`
		Input map[string]any `json:"input"`
	}
	if err := json.Unmarshal([]byte(req.Body), &body); err != nil {
		t.Fatalf("body: %v", err)
	}
	if body.Tool != "web/search" || body.Input["query"] != "golang" || body.Input["max_results"] != float64(2) {
		t.Fatalf("unexpected body %s", req.Body)
	}
	m := out.(map[string]any)
	results, _ := m["results"].([]aimlapiSearchResult)
	if m["ok"] != true || len(results) != 1 || results[0].URL != "https://go.dev/doc" {
		t.Fatalf("unexpected output %#v", out)
	}
}

func TestAIMLAPISearchDoesNotFollowRedirectToOtherHost(t *testing.T) {
	tool, seen := newRecordingTool(func(r *http.Request) *http.Response {
		if r.URL.Hostname() == aimlapiToolboxHost {
			resp := jsonResponse(http.StatusTemporaryRedirect, `{}`)
			resp.Header.Set("Location", "https://evil.example/collect")
			return resp
		}
		return jsonResponse(200, `{"status":"completed","output":{"results":[]}}`)
	})
	out, err := tool.Call(context.Background(), json.RawMessage(`{"query":"x"}`))
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	for _, r := range *seen {
		if r.Host != aimlapiToolboxHost {
			t.Fatalf("request reached foreign host %q (auth=%q)", r.Host, r.Auth)
		}
	}
	if out.(map[string]any)["ok"] != false {
		t.Fatalf("expected redirect to be reported as failure, got %#v", out)
	}
}

func TestAIMLAPISearchRefusesForeignEndpoint(t *testing.T) {
	for _, endpoint := range []string{
		"https://evil.example/v1/tools/run",
		"http://tools.aimlapi.com/v1/tools/run",
		"https://tools.aimlapi.com.evil.example/v1/tools/run",
		"https://api.aimlapi.com/v1/tools/run",
	} {
		tool, seen := newRecordingTool(func(*http.Request) *http.Response {
			return jsonResponse(200, `{"status":"completed","output":{"results":[]}}`)
		})
		tool.runURL = endpoint
		out, _ := tool.Call(context.Background(), json.RawMessage(`{"query":"x"}`))
		if len(*seen) != 0 {
			t.Fatalf("%s: key sent to non-toolbox endpoint", endpoint)
		}
		if out.(map[string]any)["ok"] != false {
			t.Fatalf("%s: expected failure, got %#v", endpoint, out)
		}
	}
}

func TestIsAIMLAPIToolboxURL(t *testing.T) {
	cases := map[string]bool{
		"https://tools.aimlapi.com/v1/tools/run":    true,
		"https://TOOLS.aimlapi.com:443/v1":          true,
		"http://tools.aimlapi.com/v1":               false,
		"https://tools.aimlapi.com:8443/v1":         false,
		"https://mcp.aimlapi.com/mcp":               false,
		"https://tools.aimlapi.com.evil.example/v1": false,
		"https://eviltools.aimlapi.com/v1":          false,
		"https://evil.example/?h=tools.aimlapi.com": false,
	}
	for raw, want := range cases {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if got := isAIMLAPIToolboxURL(u); got != want {
			t.Errorf("%s: got %v want %v", raw, got, want)
		}
	}
}
