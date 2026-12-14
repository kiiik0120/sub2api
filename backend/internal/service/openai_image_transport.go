package service

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync"
)

// OpenAITransportPolicy only affects requests already marked with the OpenAI profile.
// Pool is a bounded workload label, never an arbitrary model name or user input.
type OpenAITransportPolicy struct {
	Protocol string
	Pool     string
}

type openAITransportKey struct{}

func OpenAITransportFromContext(ctx context.Context) OpenAITransportPolicy {
	p, _ := ctx.Value(openAITransportKey{}).(OpenAITransportPolicy)
	return p
}

func openAIProtocol(s string) string {
	switch s {
	case "http1", "http2":
		return s
	}
	return ""
}

func openAITransportPolicy(account *Account, endpoint string) OpenAITransportPolicy {
	if account == nil || account.Platform != PlatformOpenAI || account.Type != AccountTypeAPIKey || isTokenHubImageAccount(account) {
		return OpenAITransportPolicy{}
	}
	policy := OpenAITransportPolicy{Protocol: openAIProtocol(account.getExtraString("openai_http_protocol"))}
	if endpoint != openAIImagesEditsEndpoint && endpoint != openAIImagesGenerationsEndpoint {
		return policy
	}
	// An explicit inheritance setting is the rollback switch for the Moldex default.
	u, err := url.Parse(strings.TrimSpace(account.GetOpenAIBaseURL()))
	moldex := err == nil && strings.EqualFold(u.Hostname(), "api.moldex.ai")
	pool := account.getExtraString("openai_image_pool")
	if pool == "isolated" || (pool != "shared" && moldex) {
		policy.Pool = "image_generation"
		if endpoint == openAIImagesEditsEndpoint {
			policy.Pool = "image_edit"
		}
	}
	protocol := account.getExtraString("openai_image_protocol")
	if v := openAIProtocol(protocol); v != "" {
		policy.Protocol = v
	} else if protocol != "inherit" && moldex {
		policy.Protocol = "http1"
	}
	return policy
}

func withOpenAITransport(req *http.Request, account *Account, endpoint string) *http.Request {
	ctx := req.Context()
	if HTTPUpstreamProfileFromContext(ctx) != HTTPUpstreamProfileOpenAI || ctx.Value(openAITransportKey{}) != nil {
		return req
	}
	policy := openAITransportPolicy(account, endpoint)
	if policy == (OpenAITransportPolicy{}) && endpoint == "" {
		return req
	}
	return req.WithContext(context.WithValue(ctx, openAITransportKey{}, policy))
}

func imageResponseFormatDefault(account *Account, parsed *OpenAIImagesRequest) string {
	if parsed.Stream || parsed.ResponseFormat != "" {
		return ""
	}
	switch f := account.getExtraString("openai_image_response_format"); f {
	case "url", "b64_json":
		return f
	}
	return ""
}

// This additional per-instance limit spans edits and generations. The existing
// distributed account limit still applies. Never queue a billable image behind a slow upload.
type imageRequestLimits struct {
	mu     sync.Mutex
	active map[int64]int
}

func (l *imageRequestLimits) acquire(account *Account) (release func(), ok bool) {
	limit := account.getExtraInt("openai_image_max_concurrency")
	if limit <= 0 {
		return nil, true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.active == nil {
		l.active = make(map[int64]int)
	}
	id := account.ID
	if l.active[id] >= limit {
		return nil, false
	}
	l.active[id]++
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.active[id]--
		if l.active[id] == 0 {
			delete(l.active, id)
		}
	}, true
}
