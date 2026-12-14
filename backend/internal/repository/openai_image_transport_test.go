package repository

import (
	"crypto/tls"
	"crypto/x509"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestImageTransportPoolIsolation(t *testing.T) {
	cfg := &config.Config{}
	cfg.Gateway.OpenAIHTTP2.Enabled = true
	cfg.Gateway.OpenAIResponseHeaderTimeout = 45
	cfg.Gateway.ConnectionPoolIsolation = config.ConnectionPoolIsolationProxy
	svc := NewHTTPUpstream(cfg).(*httpUpstreamService)
	get := func(id int64, pool, protocol string) *http.Client {
		e, err := svc.getClientEntryWithPolicy("", id, 8, service.HTTPUpstreamProfileOpenAI, false, false, service.OpenAITransportPolicy{Pool: pool, Protocol: protocol})
		require.NoError(t, err)
		return e.client
	}
	text := get(29, "", "")
	edit := get(29, "image_edit", "http1")
	require.Same(t, edit, get(29, "image_edit", "http1"))
	require.NotSame(t, edit, get(30, "image_edit", "http1"))
	require.NotSame(t, edit, get(29, "image_generation", "http1"))
	require.NotSame(t, edit, get(29, "", "http1"))
	require.NotSame(t, text, get(29, "image_edit", "http2"))
	require.Same(t, text, get(29, "", ""))
	require.Equal(t, 45*time.Second, edit.Transport.(*http.Transport).ResponseHeaderTimeout)
	require.False(t, edit.Transport.(*http.Transport).DisableKeepAlives)

	// Hold all four image responses open on a server that offers both protocols.
	type observation struct{ address, protocol string }
	requests := make(chan observation, 5)
	release := make(chan struct{})
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- observation{r.RemoteAddr, r.Proto}
		if r.URL.Path == "/edit" {
			<-release
		}
		_, _ = io.WriteString(w, "ok")
	}))
	server.EnableHTTP2 = true
	server.StartTLS()
	defer server.Close()
	defer close(release)
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	for _, client := range []*http.Client{edit, text} {
		tr := client.Transport.(*http.Transport)
		if tr.TLSClientConfig == nil {
			tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
		}
		tr.TLSClientConfig.RootCAs = roots
		client.Timeout = 8 * time.Second
		defer client.CloseIdleConnections()
	}
	done := make(chan error, 4)
	for range 4 {
		go func() {
			resp, err := edit.Get(server.URL + "/edit")
			if err == nil {
				_, err = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
			}
			done <- err
		}()
	}
	addresses := map[string]bool{}
	for range 4 {
		select {
		case v := <-requests:
			require.Equal(t, "HTTP/1.1", v.protocol)
			addresses[v.address] = true
		case err := <-done:
			t.Fatalf("image finished before release: %v", err)
		case <-time.After(5 * time.Second):
			t.Fatal("images serialized")
		}
	}
	require.Len(t, addresses, 4)
	resp, err := text.Get(server.URL + "/text")
	require.NoError(t, err)
	require.Equal(t, "HTTP/2.0", resp.Proto)
	_ = resp.Body.Close()
	for range 4 {
		release <- struct{}{}
	}
	for range 4 {
		require.NoError(t, <-done)
	}
}

func TestImageTransportSchedulerProjection(t *testing.T) {
	extra := map[string]any{"openai_http_protocol": "http2", "openai_image_pool": "isolated", "openai_image_protocol": "http1", "openai_image_response_format": "url", "openai_image_max_concurrency": 4, "openai_image_timing": "off"}
	require.Equal(t, extra, filterSchedulerExtra(extra))
}
