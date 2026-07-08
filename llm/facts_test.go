package llm

import "testing"

// wantProviderIDs is the full set of backends pkg/llm ships built in: the
// seven agent CLIs plus the three HTTP providers. A new adapter must add a
// ProviderFacts row (and this list), keeping the facts table from silently
// falling behind the adapters it describes.
var wantProviderIDs = []string{
	"claude", "opencode", "codex", "cursor", "pi", "kiro", "agy",
	"anthropic", "openai", "gemini",
}

func TestProviderFacts_CoversEveryBuiltinProvider(t *testing.T) {
	if got, want := len(ProviderFacts), len(wantProviderIDs); got != want {
		t.Errorf("len(ProviderFacts) = %d, want %d", got, want)
	}
	for _, id := range wantProviderIDs {
		if _, ok := ProviderFacts[id]; !ok {
			t.Errorf("ProviderFacts missing entry for %q", id)
		}
	}
}

// TestProviderFacts_Invariants pins the structural rules every row must
// satisfy: the map key matches the row's own ID, agent-CLI rows carry a
// binary name and HTTP rows don't.
func TestProviderFacts_Invariants(t *testing.T) {
	for key, fact := range ProviderFacts {
		if fact.ID != key {
			t.Errorf("ProviderFacts[%q].ID = %q, want %q", key, fact.ID, key)
		}
		switch fact.Kind {
		case KindAgentCLI:
			if fact.BinaryName == "" {
				t.Errorf("%s: KindAgentCLI with empty BinaryName", key)
			}
		case KindHTTP:
			if fact.BinaryName != "" {
				t.Errorf("%s: KindHTTP with non-empty BinaryName %q", key, fact.BinaryName)
			}
		default:
			t.Errorf("%s: unrecognized Kind %v", key, fact.Kind)
		}
	}
}

// TestOpencode_IsTheOnlyEitherAuthProvider pins the one deliberate exception
// to "agent CLIs authenticate through their own store, HTTP providers take a
// caller key": opencode alone supports both, via WithOpencodeBridgeKey.
func TestOpencode_IsTheOnlyEitherAuthProvider(t *testing.T) {
	for id, fact := range ProviderFacts {
		if fact.Auth != AuthEither {
			continue
		}
		if id != "opencode" {
			t.Errorf("unexpected AuthEither provider %q (only opencode should carry AuthEither)", id)
		}
	}
	if ProviderFacts["opencode"].Auth != AuthEither {
		t.Error(`ProviderFacts["opencode"].Auth != AuthEither`)
	}
}

func TestModelResolution_ClaudeIsTheOnlyPackageDefault(t *testing.T) {
	for id, fact := range ProviderFacts {
		if fact.ModelResolution != ModelResolutionPackageDefault {
			continue
		}
		if id != "claude" {
			t.Errorf("unexpected ModelResolutionPackageDefault provider %q (only claude should carry it)", id)
		}
	}
	if ProviderFacts["claude"].ModelResolution != ModelResolutionPackageDefault {
		t.Error(`ProviderFacts["claude"].ModelResolution != ModelResolutionPackageDefault`)
	}
}

func TestProviderKindString(t *testing.T) {
	cases := map[ProviderKind]string{
		KindAgentCLI:     "agent-cli",
		KindHTTP:         "http",
		ProviderKind(99): "unknown",
	}
	for k, want := range cases {
		if got := k.String(); got != want {
			t.Errorf("ProviderKind(%d).String() = %q, want %q", k, got, want)
		}
	}
}

func TestAuthMechanismString(t *testing.T) {
	cases := map[AuthMechanism]string{
		AuthOwnCLILogin:   "own-cli-login",
		AuthCallerAPIKey:  "caller-api-key",
		AuthEither:        "either",
		AuthMechanism(99): "unknown",
	}
	for a, want := range cases {
		if got := a.String(); got != want {
			t.Errorf("AuthMechanism(%d).String() = %q, want %q", a, got, want)
		}
	}
}

func TestModelResolutionString(t *testing.T) {
	cases := map[ModelResolution]string{
		ModelResolutionPackageDefault: "package-default",
		ModelResolutionCLIDefault:     "cli-default",
		ModelResolutionCallerRequired: "caller-required",
		ModelResolution(99):           "unknown",
	}
	for m, want := range cases {
		if got := m.String(); got != want {
			t.Errorf("ModelResolution(%d).String() = %q, want %q", m, got, want)
		}
	}
}
