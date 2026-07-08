---
id: pkg-llm-http-client-timeouts
type: decision
governs:
    - llm/httpclient.go
    - llm/anthropic.go
    - llm/openai.go
status: current
confidence: high
decision: |
    pkg/llm uses a package-level http.Client with transport-level timeouts (DialContext 10s, TLSHandshake 10s, ResponseHeaderTimeout 60s) and no Client.Timeout. All four HTTP call sites (Anthropic Complete, Anthropic Stream, OpenAI Complete, OpenAI Stream) share this client. http.DefaultClient is not used.
rationale: |
    http.Client.Timeout bounds the entire response-body read, from first byte to last. For SSE streaming providers (Anthropic Stream, OpenAI Stream), the body is an open event stream that legitimately delivers content for minutes. A Client.Timeout would silently terminate these connections mid-stream from the transport layer, producing truncated or aborted responses with no actionable error.
    Transport-level timeouts (DialContext, TLSHandshake, ResponseHeaderTimeout) cover the failure modes indicating a stuck server without interfering with long streaming bodies: a server that accepts TCP but never sends HTTP headers is caught by ResponseHeaderTimeout; connection refusal and TLS failures are caught by the dial and handshake timeouts.
    Per-request deadlines are the caller's responsibility via context.WithTimeout or context.WithDeadline. The pkg/llm interface accepts a context.Context on every call; cancellation propagates through exec.CommandContext (ClaudeCLI) and http.Request.WithContext (Anthropic, OpenAI).
    http.DefaultClient has zero timeouts, making it unsafe against unresponsive external services. A single package-level client shared by all four HTTP sites is simpler than four clients with identical configuration and preserves TCP connection pooling across calls to the same host.
alternatives_rejected:
    - option: Use http.DefaultClient
      reason: |
        Zero timeouts; any call to an unresponsive host blocks indefinitely. Unacceptable for a library used in latency-sensitive decide-hub and CLI pipelines.
    - option: Set Client.Timeout to a conservative value (e.g. 10 minutes)
      reason: |
        Terminates streaming responses that legitimately exceed the timeout. Correct for blocking Complete calls but wrong for Stream calls sharing the same client.
    - option: Separate http.Client instances for streaming vs blocking providers
      reason: |
        Transport-level timeouts are correct for both cases. Two clients with identical Transport config adds complexity for no behavioral benefit.
    - option: Per-request http.Client construction
      reason: |
        Creates a new Transport per request, losing TCP connection pooling and adding allocation overhead. Client configuration never varies per call.
triggers_review_if: |
    A provider is added that requires a different timeout profile (e.g. a synchronous API with known short response times where a full Client.Timeout is safe); or the ResponseHeaderTimeout of 60s is observed to produce false positives against a slow but valid server.
supersedes: null
last_validated: 2026-05
gaps_identified:
    - governs may consolidate to pkg/llm/*.go (covers all 3 listed files)
patterns:
    - Package-level httpClient var used in all Do() calls across pkg/llm
    - http.Transport with DialContext, TLSHandshakeTimeout, ResponseHeaderTimeout set
    - No Client.Timeout field set on the package-level httpClient
    - Per-request cancellation via context passed to http.NewRequestWithContext
antipatterns:
    - http.DefaultClient.Do() in any pkg/llm provider
    - Client.Timeout set on the package-level HTTP client
    - Per-provider or per-request http.Client construction
    - Transport-level timeouts omitted (zero-timeout transport)
mechanical_checks:
    - description: http.DefaultClient used in pkg/llm providers
      regex: http\.DefaultClient
      severity: contradicts
      files: llm/**/*.go
    - description: Client.Timeout set in pkg/llm http client
      regex: Client\.Timeout\s*=
      severity: contradicts
      files: llm/**/*.go
---

The three transport timeout values reflect distinct failure classes:

- **DialContext 10s**: bounds TCP connection establishment. A host that cannot be reached at the network layer fails here, not after waiting for HTTP content.
- **TLSHandshakeTimeout 10s**: bounds the TLS negotiation. A server presenting an invalid certificate or stalling during handshake fails here.
- **ResponseHeaderTimeout 60s**: bounds the wait between sending the request and receiving the first response header byte. A server that accepts the connection but never processes the request (e.g. an overloaded queue) fails here.

None of these timeouts apply after the first header byte is received, which is what keeps SSE streams alive for their full duration.

The `httpClient` variable in `httpclient.go` is unexported and package-scoped. Providers reference it directly; no constructor injection is needed because the timeout configuration is constant and identical for all providers in the package.
