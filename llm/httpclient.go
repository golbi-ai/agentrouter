package llm

import (
	"net"
	"net/http"
	"time"
)

// httpClient is the shared client for the Anthropic and OpenAI providers. It
// bounds connection setup (dial, TLS handshake, waiting for response headers)
// so a wedged socket can't hang a caller who forgot to set a context deadline
// — but it deliberately sets NO Client.Timeout: that covers the whole body
// read and would truncate long streaming (SSE) responses. Per-request
// deadlines and cancellation come from the caller's context.
var httpClient = &http.Client{
	Transport: &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
	},
}
