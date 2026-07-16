package llm

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestResolveModel pins that resolveModel is a pure explicit-else-default
// step: this package reads no environment variables for model
// configuration — a caller-side override is resolved by the caller before
// Opts.Model reaches this package.
func TestResolveModel(t *testing.T) {
	if got := resolveModel(""); got != defaultModel {
		t.Errorf("resolveModel(\"\") = %q, want default %q", got, defaultModel)
	}
	if got := resolveModel("opus"); got != "opus" {
		t.Errorf("resolveModel(explicit) = %q, want %q", got, "opus")
	}
}

// TestCliErrorDetail pins the non-zero-exit error contract (issue #111):
// the failure detail comes from the JSON envelope's result text when stdout
// parses, else raw stdout; stderr is appended whenever non-empty; the whole
// detail is length-bounded. Before this contract, an API error reported in
// stdout surfaced as a contentless "exit status 1:".
func TestCliErrorDetail(t *testing.T) {
	cases := []struct {
		name           string
		stdout, stderr string
		want           string
	}{
		{
			name:   "json envelope result preferred",
			stdout: `{"type":"result","is_error":true,"result":"API Error: Usage credits required for 1M context"}`,
			want:   "API Error: Usage credits required for 1M context",
		},
		{
			name:   "plain text stdout fallback",
			stdout: "API Error: Prompt is too long\n",
			want:   "API Error: Prompt is too long",
		},
		{
			name:   "stderr appended to stdout detail",
			stdout: `{"result":"boom"}`,
			stderr: "warning: something\n",
			want:   "boom | stderr: warning: something",
		},
		{
			name:   "stderr alone when stdout empty",
			stderr: "fatal: no api key\n",
			want:   "fatal: no api key",
		},
		{
			name: "both empty",
			want: "",
		},
		{
			name:   "json with empty result falls back to raw stdout",
			stdout: `{"is_error":true,"result":""}`,
			want:   `{"is_error":true,"result":""}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := cliErrorDetail([]byte(tc.stdout), []byte(tc.stderr)); got != tc.want {
				t.Errorf("cliErrorDetail = %q, want %q", got, tc.want)
			}
		})
	}

	t.Run("length bounded", func(t *testing.T) {
		got := cliErrorDetail([]byte(strings.Repeat("x", 3*errDetailMaxLen)), nil)
		if len(got) <= errDetailMaxLen || len(got) > errDetailMaxLen+4 {
			t.Errorf("detail length = %d, want bounded to ~%d", len(got), errDetailMaxLen)
		}
		if !strings.HasSuffix(got, "…") {
			t.Error("truncated detail should end with ellipsis")
		}
	})
}

// TestCliExitError pins issue #154: a non-zero claude exit that wrote neither
// stdout nor stderr must not surface as a contentless "exit status N:". The
// empty case wraps ErrNoOutput (detectable via errors.Is) while preserving the
// underlying exit error; the non-empty case keeps appending captured detail and
// must not be mistaken for the no-output case.
func TestCliExitError(t *testing.T) {
	exit := errors.New("exit status 1")

	t.Run("empty output wraps ErrNoOutput with content", func(t *testing.T) {
		err := cliExitError(exit, nil, nil)
		if !errors.Is(err, ErrNoOutput) {
			t.Errorf("errors.Is(err, ErrNoOutput) = false, want true (err=%v)", err)
		}
		if !errors.Is(err, exit) {
			t.Errorf("errors.Is(err, exit) = false, want true (err=%v)", err)
		}
		if msg := err.Error(); strings.HasSuffix(strings.TrimSpace(msg), ":") {
			t.Errorf("error is contentless, got %q", msg)
		}
	})

	t.Run("captured detail preserved and not flagged ErrNoOutput", func(t *testing.T) {
		err := cliExitError(exit, []byte("API Error: Prompt is too long\n"), nil)
		if errors.Is(err, ErrNoOutput) {
			t.Error("non-empty output must not wrap ErrNoOutput")
		}
		if got, want := err.Error(), "exit status 1: API Error: Prompt is too long"; got != want {
			t.Errorf("err = %q, want %q", got, want)
		}
	})
}

func TestBuildArgs(t *testing.T) {
	tests := []struct {
		name string
		opts Opts
		want []string // substrings that must appear in the args
		deny []string // substrings that must NOT appear
	}{
		{
			name: "default stdin prompt",
			opts: Opts{Prompt: "hello"},
			// The literal pins the default: opus[1m] keeps the 1M context
			// window on subscription-window billing (issue #111). defaultModel
			// is intentionally unexported (pkg-llm-vendor-neutral-extraction-prep) —
			// if this literal changes, any downstream code that mirrors it for a
			// user-facing override notice must change too.
			want: []string{"--print", "--model", "opus[1m]"},
			deny: []string{"-p"},
		},
		{
			name: "prompt via arg",
			opts: Opts{Prompt: "hello", PromptViaArg: true},
			want: []string{"-p", "--model"},
		},
		{
			name: "output format json",
			opts: Opts{Prompt: "hello", OutputFormat: "json"},
			want: []string{"--print", "--output-format"},
		},
		{
			name: "output format stream-json suppresses print",
			opts: Opts{Prompt: "hello", OutputFormat: "stream-json", PromptViaArg: true},
			want: []string{"--output-format"},
			deny: []string{"--print"},
		},
		{
			name: "session resume",
			opts: Opts{Prompt: "hello", PromptViaArg: true, SessionID: "abc-123"},
			want: []string{"--resume"},
		},
		{
			name: "fork session",
			opts: Opts{Prompt: "hello", PromptViaArg: true, SessionID: "abc-123", ForkSession: true},
			want: []string{"--resume", "--fork-session"},
		},
		{
			name: "custom model",
			opts: Opts{Prompt: "hello", Model: "opus"},
			want: []string{"--model", "opus"},
			deny: []string{"sonnet"},
		},
		{
			name: "system prompt",
			opts: Opts{Prompt: "hello", SystemPrompt: "You are helpful."},
			want: []string{"--append-system-prompt"},
		},
		{
			name: "verbose",
			opts: Opts{Prompt: "hello", Verbose: true},
			want: []string{"--verbose"},
		},
		{
			name: "isolate settings emits setting-sources flag",
			opts: Opts{Prompt: "hello", IsolateSettings: true},
			want: []string{"--setting-sources", "project,local"},
		},
		{
			name: "no isolation by default (chat path)",
			opts: Opts{Prompt: "hello"},
			deny: []string{"--setting-sources"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			args := BuildArgs(tt.opts)

			for _, w := range tt.want {
				if !containsArg(args, w) {
					t.Errorf("args %v should contain %q", args, w)
				}
			}
			for _, d := range tt.deny {
				if containsArg(args, d) {
					t.Errorf("args %v should NOT contain %q", args, d)
				}
			}
		})
	}
}

// containsArg checks if an exact arg exists in the slice.
func containsArg(args []string, target string) bool {
	for _, a := range args {
		if a == target {
			return true
		}
	}
	return false
}

func TestParseJSONResponse(t *testing.T) {
	t.Run("successful response", func(t *testing.T) {
		data := []byte(`{"result": "hello world", "is_error": false}`)
		result, err := parseJSONResponse(data)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if result != "hello world" {
			t.Errorf("result = %q, want %q", result, "hello world")
		}
	})

	t.Run("error response", func(t *testing.T) {
		data := []byte(`{"result": "something went wrong", "is_error": true}`)
		_, err := parseJSONResponse(data)
		if err == nil {
			t.Fatal("expected error for is_error: true, got nil")
		}
		if !strings.Contains(err.Error(), "something went wrong") {
			t.Errorf("error = %q, want it to contain the error message", err.Error())
		}
	})

	t.Run("invalid JSON", func(t *testing.T) {
		data := []byte(`not json`)
		_, err := parseJSONResponse(data)
		if err == nil {
			t.Fatal("expected error for invalid JSON, got nil")
		}
	})

	t.Run("result trimmed", func(t *testing.T) {
		data := []byte(`{"result": "  padded  ", "is_error": false}`)
		result, err := parseJSONResponse(data)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if result != "padded" {
			t.Errorf("result = %q, want %q (should be trimmed)", result, "padded")
		}
	})
}

func TestParseJSONResult_Stats(t *testing.T) {
	t.Run("full stats", func(t *testing.T) {
		data := []byte(`{
			"result": "hello",
			"is_error": false,
			"total_cost_usd": 0.045,
			"duration_ms": 12345,
			"duration_api_ms": 11000,
			"num_turns": 1,
			"usage": {
				"input_tokens": 35000,
				"output_tokens": 58,
				"cache_creation_input_tokens": 35523,
				"cache_read_input_tokens": 0
			}
		}`)
		r, err := parseJSONResult(data)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if r.Text != "hello" {
			t.Errorf("Text = %q, want %q", r.Text, "hello")
		}
		if r.Stats == nil {
			t.Fatal("Stats should be non-nil for json output")
		}
		if r.Stats.TotalCostUSD != 0.045 {
			t.Errorf("TotalCostUSD = %v, want 0.045", r.Stats.TotalCostUSD)
		}
		if r.Stats.DurationMS != 12345 {
			t.Errorf("DurationMS = %v, want 12345", r.Stats.DurationMS)
		}
		if r.Stats.DurationAPIMS != 11000 {
			t.Errorf("DurationAPIMS = %v, want 11000", r.Stats.DurationAPIMS)
		}
		if r.Stats.NumTurns != 1 {
			t.Errorf("NumTurns = %v, want 1", r.Stats.NumTurns)
		}
		if r.Stats.Usage.InputTokens != 35000 {
			t.Errorf("InputTokens = %v, want 35000", r.Stats.Usage.InputTokens)
		}
		if r.Stats.Usage.OutputTokens != 58 {
			t.Errorf("OutputTokens = %v, want 58", r.Stats.Usage.OutputTokens)
		}
		if r.Stats.Usage.CacheCreationInputTokens != 35523 {
			t.Errorf("CacheCreationInputTokens = %v, want 35523", r.Stats.Usage.CacheCreationInputTokens)
		}
	})

	t.Run("missing stats fields", func(t *testing.T) {
		data := []byte(`{"result": "hello", "is_error": false}`)
		r, err := parseJSONResult(data)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if r.Stats == nil {
			t.Fatal("Stats should be non-nil even when fields are absent")
		}
		if r.Stats.TotalCostUSD != 0 {
			t.Errorf("TotalCostUSD = %v, want 0 (zero value)", r.Stats.TotalCostUSD)
		}
		if r.Stats.Usage.InputTokens != 0 {
			t.Errorf("InputTokens = %v, want 0 (zero value)", r.Stats.Usage.InputTokens)
		}
	})

	t.Run("error response", func(t *testing.T) {
		data := []byte(`{"result": "bad", "is_error": true}`)
		_, err := parseJSONResult(data)
		if err == nil {
			t.Fatal("expected error for is_error: true")
		}
	})
}

func TestUsageTotalInputTokens(t *testing.T) {
	u := Usage{InputTokens: 100, CacheCreationInputTokens: 35000, CacheReadInputTokens: 27000}
	if got := u.TotalInputTokens(); got != 62100 {
		t.Errorf("TotalInputTokens() = %d, want 62100", got)
	}

	zero := Usage{}
	if got := zero.TotalInputTokens(); got != 0 {
		t.Errorf("TotalInputTokens() on zero Usage = %d, want 0", got)
	}
}

func TestApplyBatchPolicy_ForcesIsolation(t *testing.T) {
	// Batch entry points (Run, runStreamJSON) must force IsolateSettings = true
	// regardless of what the caller passed, so subprocess claude calls do
	// not inherit user-level settings or hooks.
	got := applyBatchPolicy(Opts{Prompt: "hello"})
	if !got.IsolateSettings {
		t.Error("applyBatchPolicy should force IsolateSettings = true (caller left it false)")
	}
	got = applyBatchPolicy(Opts{Prompt: "hello", IsolateSettings: true})
	if !got.IsolateSettings {
		t.Error("applyBatchPolicy should keep IsolateSettings = true when already set")
	}
}

func TestBuildArgs_JSONOutputFormat(t *testing.T) {
	args := BuildArgs(Opts{Prompt: "hello", OutputFormat: "json"})
	hasJSON := false
	hasPrint := false
	for _, a := range args {
		if a == "json" {
			hasJSON = true
		}
		if a == "--print" {
			hasPrint = true
		}
	}
	if !hasJSON {
		t.Error("--output-format json should be present")
	}
	if !hasPrint {
		t.Error("--print should still be present alongside --output-format json")
	}
}

// TestCLIJSONSchema invokes the real Claude CLI and validates that the
// stream-json result event (the batch Complete path) and the JSON envelope
// contain every field Stats/Usage depend on. Gated behind
// DECIDE_INTEGRATION=1 (or its AGENTROUTER_INTEGRATION=1 alias) so it never
// runs in normal go test or CI.
func TestCLIJSONSchema(t *testing.T) {
	if os.Getenv("DECIDE_INTEGRATION") != "1" && os.Getenv("AGENTROUTER_INTEGRATION") != "1" {
		t.Skip("set DECIDE_INTEGRATION=1 or AGENTROUTER_INTEGRATION=1 to run live CLI tests")
	}
	if _, err := exec.LookPath("claude"); err != nil {
		t.Skip("claude CLI not on PATH")
	}

	r, err := runStreamJSON(Opts{Prompt: "say just the word hello", Model: "haiku"})
	if err != nil {
		t.Fatalf("runStreamJSON: %v", err)
	}

	if r.Text == "" {
		t.Error("expected non-empty text result")
	}
	if r.Stats == nil {
		t.Fatal("Stats should be non-nil from stream-json output")
	}

	// Verify Stats fields are populated (not just zero-value defaults).
	if r.Stats.DurationMS <= 0 {
		t.Errorf("DurationMS = %d, want > 0", r.Stats.DurationMS)
	}
	if r.Stats.DurationAPIMS <= 0 {
		t.Errorf("DurationAPIMS = %d, want > 0", r.Stats.DurationAPIMS)
	}
	if r.Stats.NumTurns <= 0 {
		t.Errorf("NumTurns = %d, want > 0", r.Stats.NumTurns)
	}

	// Usage tokens: a trivial prompt still produces input and output tokens.
	if r.Stats.Usage.InputTokens <= 0 {
		t.Errorf("Usage.InputTokens = %d, want > 0", r.Stats.Usage.InputTokens)
	}
	if r.Stats.Usage.OutputTokens <= 0 {
		t.Errorf("Usage.OutputTokens = %d, want > 0", r.Stats.Usage.OutputTokens)
	}

	// Re-parse the raw CLI output to check for fields we might be missing.
	// Run again with raw exec to get the unprocessed JSON.
	args := BuildArgs(Opts{Prompt: "say just the word hello", Model: "haiku", OutputFormat: "json"})
	cmd := exec.Command("claude", args...)
	cmd.Stdin = strings.NewReader("say just the word hello")
	raw, err := cmd.Output()
	if err != nil {
		t.Fatalf("raw CLI exec: %v", err)
	}

	var envelope map[string]any
	if err := json.Unmarshal(raw, &envelope); err != nil {
		t.Fatalf("unmarshal raw JSON: %v", err)
	}

	// Top-level fields our Stats struct depends on.
	requiredTopLevel := []string{
		"result", "is_error", "duration_ms", "duration_api_ms",
		"num_turns", "total_cost_usd", "usage", "session_id",
	}
	for _, key := range requiredTopLevel {
		if _, ok := envelope[key]; !ok {
			t.Errorf("CLI JSON missing top-level field %q — Stats struct may need updating", key)
		}
	}

	// Usage sub-fields our Usage struct depends on.
	usage, ok := envelope["usage"].(map[string]any)
	if !ok {
		t.Fatal("usage field is not an object")
	}
	requiredUsage := []string{
		"input_tokens", "output_tokens",
		"cache_creation_input_tokens", "cache_read_input_tokens",
	}
	for _, key := range requiredUsage {
		if _, ok := usage[key]; !ok {
			t.Errorf("CLI JSON missing usage.%s — Usage struct may need updating", key)
		}
	}

	// Log fields present in the envelope but NOT in our structs, so we
	// notice new fields we might want to capture.
	knownTopLevel := map[string]bool{
		"type": true, "subtype": true, "is_error": true,
		"api_error_status": true, "duration_ms": true, "duration_api_ms": true,
		"num_turns": true, "result": true, "stop_reason": true,
		"session_id": true, "total_cost_usd": true, "usage": true,
		"modelUsage": true, "permission_denials": true,
		"terminal_reason": true, "fast_mode_state": true, "uuid": true,
		"messages": true,
	}
	for key := range envelope {
		if !knownTopLevel[key] {
			t.Logf("NOTE: CLI JSON contains unrecognized top-level field %q — consider adding to Stats", key)
		}
	}

	knownUsage := map[string]bool{
		"input_tokens": true, "output_tokens": true,
		"cache_creation_input_tokens": true, "cache_read_input_tokens": true,
		"server_tool_use": true, "service_tier": true,
		"cache_creation": true, "inference_geo": true,
		"iterations": true, "speed": true,
	}
	for key := range usage {
		if !knownUsage[key] {
			t.Logf("NOTE: CLI JSON contains unrecognized usage field %q — consider adding to Usage", key)
		}
	}
}

// TestClaudeEnv asserts the env scrubbing contract every claude spawn site
// relies on: a caller's Anthropic routing and auth variables are stripped so
// the subprocess uses its own endpoint/credentials, while ANTHROPIC_MODEL is
// deliberately preserved because the explicit --model flag already wins
// over it. This guards against re-introducing the regression where a
// model-only scrub leaked BASE_URL/API_KEY/AUTH_TOKEN.
func TestClaudeEnv(t *testing.T) {
	t.Setenv("ANTHROPIC_BASE_URL", "https://gateway.example/v1")
	t.Setenv("ANTHROPIC_API_KEY", "sk-leaked-key")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "leaked-token")
	t.Setenv("ANTHROPIC_MODEL", "some-caller-model")
	t.Setenv("DECIDE_ENV_TEST_CONTROL", "keep-me")

	got := map[string]string{}
	for _, kv := range ClaudeEnv() {
		k, v, _ := strings.Cut(kv, "=")
		got[k] = v
	}

	// The three API-config vars must be stripped at every spawn site.
	for _, stripped := range []string{"ANTHROPIC_BASE_URL", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN"} {
		if _, present := got[stripped]; present {
			t.Errorf("%s leaked into the claude subprocess env; it must be stripped", stripped)
		}
	}

	// ANTHROPIC_MODEL is intentionally NOT stripped: --model already wins,
	// and stripping it would reverse this deliberate carve-out.
	if v, present := got["ANTHROPIC_MODEL"]; !present || v != "some-caller-model" {
		t.Errorf("ANTHROPIC_MODEL = (%q, present=%v), want preserved as %q", v, present, "some-caller-model")
	}

	// Unrelated caller variables pass through untouched — the scrub is
	// targeted, not a wholesale env wipe.
	if got["DECIDE_ENV_TEST_CONTROL"] != "keep-me" {
		t.Errorf("DECIDE_ENV_TEST_CONTROL = %q, want unrelated vars preserved", got["DECIDE_ENV_TEST_CONTROL"])
	}
}

// parseStreamJSONResult assembles the batch Complete response from stream-json
// events. The live failure mode it guards against: a long turn split across
// two assistant messages whose result event carries only the second message,
// front-truncating the completion.
func TestParseStreamJSONResultMultiMessage(t *testing.T) {
	data := []byte(`{"type":"system","subtype":"init","session_id":"s1"}
{"type":"assistant","message":{"id":"m1","content":[{"type":"text","text":"{\"first\":1,"}]}}
{"type":"assistant","message":{"id":"m2","content":[{"type":"text","text":"\"second\":2}"}]}}
{"type":"result","subtype":"success","session_id":"s1","result":"\"second\":2}","duration_ms":1200,"duration_api_ms":900,"num_turns":1,"total_cost_usd":0.05,"modelUsage":{"claude-sonnet-5":{"inputTokens":100,"outputTokens":50,"cacheReadInputTokens":20,"cacheCreationInputTokens":10}}}`)
	r, err := parseStreamJSONResult(data)
	if err != nil {
		t.Fatalf("parseStreamJSONResult: %v", err)
	}
	if r.Text != `{"first":1,"second":2}` {
		t.Fatalf("Text = %q, want the full concatenated turn", r.Text)
	}
	if r.SessionID != "s1" {
		t.Fatalf("SessionID = %q", r.SessionID)
	}
	if r.Stats == nil || r.Stats.DurationMS != 1200 || r.Stats.DurationAPIMS != 900 || r.Stats.NumTurns != 1 {
		t.Fatalf("Stats = %+v", r.Stats)
	}
	if r.Stats.Usage.InputTokens != 100 || r.Stats.Usage.OutputTokens != 50 ||
		r.Stats.Usage.CacheReadInputTokens != 20 || r.Stats.Usage.CacheCreationInputTokens != 10 {
		t.Fatalf("Usage = %+v, want modelUsage-summed values", r.Stats.Usage)
	}
}

func TestParseStreamJSONResultSameMessageRewriteKeepsLast(t *testing.T) {
	data := []byte(`{"type":"assistant","message":{"id":"m1","content":[{"type":"text","text":"draft"}]}}
{"type":"assistant","message":{"id":"m1","content":[{"type":"text","text":"final answer"}]}}
{"type":"result","subtype":"success","result":"final answer"}`)
	r, err := parseStreamJSONResult(data)
	if err != nil {
		t.Fatalf("parseStreamJSONResult: %v", err)
	}
	if r.Text != "final answer" {
		t.Fatalf("Text = %q, want the rewrite to win within one message", r.Text)
	}
}

func TestParseStreamJSONResultFallsBackToResultText(t *testing.T) {
	data := []byte(`{"type":"result","subtype":"success","result":"envelope only","usage":{"input_tokens":5,"output_tokens":2}}`)
	r, err := parseStreamJSONResult(data)
	if err != nil {
		t.Fatalf("parseStreamJSONResult: %v", err)
	}
	if r.Text != "envelope only" {
		t.Fatalf("Text = %q, want result-event fallback", r.Text)
	}
	if r.Stats == nil || r.Stats.Usage.InputTokens != 5 {
		t.Fatalf("Stats = %+v, want top-level usage fallback", r.Stats)
	}
}

func TestParseStreamJSONResultErrorAndEmpty(t *testing.T) {
	if _, err := parseStreamJSONResult([]byte(`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"boom"}`)); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("is_error result must surface as error, got %v", err)
	}
	if _, err := parseStreamJSONResult(nil); err == nil {
		t.Fatal("empty stream output must be an error, matching the json path's parse failure")
	}
	// Malformed lines are skipped, matching the streaming goroutine's posture.
	data := []byte("not json\n" + `{"type":"assistant","message":{"id":"m1","content":[{"type":"text","text":"ok"}]}}`)
	r, err := parseStreamJSONResult(data)
	if err != nil || r.Text != "ok" {
		t.Fatalf("malformed-line tolerance: text=%q err=%v", r.Text, err)
	}
}
