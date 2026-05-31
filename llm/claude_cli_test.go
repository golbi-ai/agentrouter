package llm

import (
	"testing"
	"time"
)

func TestHashMessagesDeterministicAndDistinct(t *testing.T) {
	a := hashMessages("sys", []Message{{RoleUser, "hello"}})
	b := hashMessages("sys", []Message{{RoleUser, "hello"}})
	if a != b {
		t.Error("hashMessages not deterministic for equal input")
	}
	if a == hashMessages("sys", []Message{{RoleUser, "world"}}) {
		t.Error("different content produced same hash")
	}
	if a == hashMessages("other", []Message{{RoleUser, "hello"}}) {
		t.Error("different system produced same hash")
	}
	if a == hashMessages("sys", []Message{{RoleAssistant, "hello"}}) {
		t.Error("different role produced same hash")
	}
}

// The cache hinges on this: a fan-out follow-up's lookup key (the stable
// prefix = all but the last message) must equal the prime's store key (its
// full input). This is what lets [corpus, diff] fork the session primed with
// [corpus].
func TestHashPrefixRelationship(t *testing.T) {
	corpus := Message{RoleUser, "big shared corpus"}
	diff := Message{RoleUser, "batch-specific diff"}

	primeStoreKey := hashMessages("sys", []Message{corpus})
	followUp := []Message{corpus, diff}
	followUpLookupKey := hashMessages("sys", followUp[:len(followUp)-1])

	if primeStoreKey != followUpLookupKey {
		t.Error("follow-up lookup key does not match prime store key; fan-out cache would miss")
	}
}

func TestSessionStoreLookupAndTTL(t *testing.T) {
	now := time.Unix(1000, 0)
	c := &ClaudeCLI{
		now:      func() time.Time { return now },
		sessions: map[string]sessionEntry{},
	}

	c.storeSession("k", "sess-1")
	if id, ok := c.lookupSession("k"); !ok || id != "sess-1" {
		t.Fatalf("lookup after store = (%q, %v), want (sess-1, true)", id, ok)
	}

	// Empty session ids are not stored.
	c.storeSession("empty", "")
	if _, ok := c.lookupSession("empty"); ok {
		t.Error("empty session id was stored")
	}

	// Within TTL: still a hit.
	now = now.Add(cliCacheTTL - time.Second)
	if _, ok := c.lookupSession("k"); !ok {
		t.Error("entry expired before TTL")
	}

	// Past TTL: miss, and the stale entry is evicted.
	now = now.Add(2 * time.Second)
	if _, ok := c.lookupSession("k"); ok {
		t.Error("entry survived past TTL")
	}
	if _, present := c.sessions["k"]; present {
		t.Error("expired entry not evicted from map")
	}
}

func TestFlatten(t *testing.T) {
	if got := flatten([]Message{{RoleUser, "just this"}}); got != "just this" {
		t.Errorf("single-message flatten = %q, want %q", got, "just this")
	}
	got := flatten([]Message{{RoleUser, "hi"}, {RoleAssistant, "hello"}, {RoleUser, "bye"}})
	want := "User: hi\n\nAssistant: hello\n\nUser: bye"
	if got != want {
		t.Errorf("multi-message flatten = %q, want %q", got, want)
	}
}
