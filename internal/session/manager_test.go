package session

import (
	"testing"
	"time"

	"github.com/codag-megalith/codag-cli/internal/api"
)

func TestSessionManager(t *testing.T) {
	mgr := DefaultManager()
	s := mgr.GetOrCreate("test-sess-1", "api-service")

	if s.ID != "test-sess-1" || s.Service != "api-service" {
		t.Fatalf("unexpected session: %+v", s)
	}

	s.AppendLines([]string{"line 1", "line 2"})
	if len(s.Lines) != 2 {
		t.Fatalf("lines count = %d, want 2", len(s.Lines))
	}

	s.UpdateCompact(&api.CompactResponse{Text: "summary text"})
	snap, err := s.GetSnapshot()
	if err != nil {
		t.Fatalf("GetSnapshot: %v", err)
	}
	if snap.Text != "summary text" {
		t.Fatalf("snapshot text = %q, want 'summary text'", snap.Text)
	}

	list := mgr.List()
	if len(list) == 0 {
		t.Fatal("List() returned empty")
	}
}
