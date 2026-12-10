package session

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

func TestSaveNoOpWhenDirEmpty(t *testing.T) {
	var s Session
	if err := s.Save("", "/repo"); err != nil {
		t.Fatalf("Save with empty dir failed: %v", err)
	}
	if s.ID != "" || !s.CreatedAt.IsZero() || !s.UpdatedAt.IsZero() {
		t.Fatalf("empty-dir Save mutated session: %+v", s)
	}
}

func TestSaveAndRestoreTimestampsAndHistory(t *testing.T) {
	dir := t.TempDir()
	root := "/workspace/project"

	s := Session{
		Stop: "all done",
		History: []model.Message{
			{Role: "user", Text: "hello"},
			{Role: "assistant", Text: "hi there"},
		},
	}
	before := time.Now().UTC().Add(-time.Second)
	if err := s.Save(dir, root); err != nil {
		t.Fatalf("first Save failed: %v", err)
	}
	if s.ID == "" {
		t.Fatal("expected generated session ID")
	}
	if s.CreatedAt.IsZero() || s.UpdatedAt.IsZero() {
		t.Fatalf("expected non-zero CreatedAt/UpdatedAt, got %+v", s)
	}
	if s.CreatedAt.Before(before) || s.UpdatedAt.Before(s.CreatedAt) {
		t.Fatalf("unexpected timestamps: CreatedAt=%v UpdatedAt=%v", s.CreatedAt, s.UpdatedAt)
	}

	origCreated := s.CreatedAt
	origUpdated := s.UpdatedAt
	time.Sleep(15 * time.Millisecond)

	s.History = append(s.History, model.Message{Role: "user", Text: "follow up"})
	s.Stop = "second stop"
	if err := s.Save(dir, root); err != nil {
		t.Fatalf("second Save failed: %v", err)
	}
	if !s.CreatedAt.Equal(origCreated) {
		t.Fatalf("CreatedAt changed on re-save: got %v, want %v", s.CreatedAt, origCreated)
	}
	if !s.UpdatedAt.After(origUpdated) {
		t.Fatalf("UpdatedAt did not advance: orig=%v new=%v", origUpdated, s.UpdatedAt)
	}

	var restored Session
	pending, err := restored.Restore(dir, root, s.ID)
	if err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if len(pending) != 0 {
		t.Fatalf("expected no pending tool recovery, got %+v", pending)
	}
	if restored.ID != s.ID || restored.Project != root || restored.Stop != "second stop" {
		t.Fatalf("unexpected restored metadata: %+v", restored)
	}
	if !restored.CreatedAt.Equal(origCreated) || !restored.UpdatedAt.Equal(s.UpdatedAt) {
		t.Fatalf("timestamps not preserved across restore: got (%v, %v), want (%v, %v)",
			restored.CreatedAt, restored.UpdatedAt, origCreated, s.UpdatedAt)
	}
	if len(restored.History) != 3 {
		t.Fatalf("restored history length = %d, want 3", len(restored.History))
	}
}

func TestRestoreValidationAndPendingToolRecovery(t *testing.T) {
	dir := t.TempDir()
	root := "/repo"

	// Invalid ID format
	var s Session
	if _, err := s.Restore(dir, root, "../bad"); err == nil {
		t.Fatal("expected error for invalid session ID")
	}
	if _, err := s.Restore(dir, root, "AAAAAAAAAAAAAAAAAAAAAAAAAA"); err == nil {
		t.Fatal("expected error for missing session file")
	}

	// Pending tool recovery: one started (unknown outcome) + one not started
	pendingSession := Session{
		Started: "c1",
		History: []model.Message{
			{Role: "user", Text: "run tools"},
			{
				Role: "assistant",
				Calls: []model.Call{
					{ID: "c1", Fn: model.Function{Name: "run_command", Arguments: `{}`}},
					{ID: "c2", Fn: model.Function{Name: "edit_file", Arguments: `{}`}},
				},
			},
		},
	}
	if err := pendingSession.Save(dir, root); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	// Wrong workspace rejected
	var wrongRoot Session
	if _, err := wrongRoot.Restore(dir, "/other-repo", pendingSession.ID); err == nil {
		t.Fatal("expected error when restoring from wrong workspace")
	}

	var recovered Session
	pending, err := recovered.Restore(dir, root, pendingSession.ID)
	if err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if len(pending) != 2 {
		t.Fatalf("expected 2 recovered tool messages, got %d", len(pending))
	}
	if pending[0].ID != "c1" || pending[0].Text != "unknown outcome" {
		t.Fatalf("pending[0] = %+v, want c1 unknown outcome", pending[0])
	}
	if pending[1].ID != "c2" || pending[1].Text != "not started" {
		t.Fatalf("pending[1] = %+v, want c2 not started", pending[1])
	}
	if recovered.Started != "" {
		t.Fatalf("expected Started to be cleared after restore, got %q", recovered.Started)
	}

	// Pending tool when Started is empty -> all pending marked unknown outcome
	emptyStarted := Session{
		History: []model.Message{
			{Role: "user", Text: "go"},
			{Role: "assistant", Calls: []model.Call{{ID: "c9", Fn: model.Function{Name: "read_file", Arguments: `{}`}}}},
		},
	}
	if err := emptyStarted.Save(dir, root); err != nil {
		t.Fatal(err)
	}
	var rec2 Session
	pending2, err := rec2.Restore(dir, root, emptyStarted.ID)
	if err != nil || len(pending2) != 1 || pending2[0].Text != "unknown outcome" {
		t.Fatalf("unexpected recovery when Started empty: pending=%+v err=%v", pending2, err)
	}

	// Invalid summary cut
	badSummary := Session{
		ID:      "BBBBBBBBBBBBBBBBBBBBBBBBBB",
		Project: root,
		Cut:     1,
		Summary: "",
		History: []model.Message{{Role: "user", Text: "a"}, {Role: "user", Text: "b"}},
	}
	writeRawSession(t, dir, badSummary.ID+".json", badSummary)
	if _, err := s.Restore(dir, root, badSummary.ID); err == nil {
		t.Fatal("expected invalid summary error")
	}

	// Unexpected tool result without call
	unexpectedTool := Session{
		ID:      "CCCCCCCCCCCCCCCCCCCCCCCCCC",
		Project: root,
		History: []model.Message{{Role: "tool", ID: "orphan", Text: "ok"}},
	}
	writeRawSession(t, dir, unexpectedTool.ID+".json", unexpectedTool)
	if _, err := s.Restore(dir, root, unexpectedTool.ID); err == nil {
		t.Fatal("expected unexpected result error")
	}

	// Mismatched tool call/result history
	badToolOrder := Session{
		ID:      "DDDDDDDDDDDDDDDDDDDDDDDDDD",
		Project: root,
		History: []model.Message{
			{Role: "assistant", Calls: []model.Call{{ID: "c1", Fn: model.Function{Name: "x", Arguments: `{}`}}}},
			{Role: "tool", ID: "wrong-id", Text: "ok"},
		},
	}
	writeRawSession(t, dir, badToolOrder.ID+".json", badToolOrder)
	if _, err := s.Restore(dir, root, badToolOrder.ID); err == nil {
		t.Fatal("expected invalid tool history error")
	}
}

func TestListAndListSummariesNewestFirstWithLegacyAndSkipping(t *testing.T) {
	dir := t.TempDir()
	root := "/project/a"

	t1 := time.Date(2026, 1, 10, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 1, 10, 11, 0, 0, 0, time.UTC)
	t3 := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)

	// Session with explicit UpdatedAt t1 (oldest)
	writeRawSession(t, dir, "AAAAAAAAAAAAAAAAAAAAAAAAAA.json", Session{
		ID:        "AAAAAAAAAAAAAAAAAAAAAAAAAA",
		Project:   root,
		Stop:      "oldest",
		CreatedAt: t1,
		UpdatedAt: t1,
		History:   []model.Message{{Role: "user", Text: "1"}},
	})
	// Two sessions tied on UpdatedAt t3 -> tie-break by ID descending (ZZZZ... before MMMM...)
	writeRawSession(t, dir, "MMMMMMMMMMMMMMMMMMMMMMMMMM.json", Session{
		ID:        "MMMMMMMMMMMMMMMMMMMMMMMMMM",
		Project:   root,
		Stop:      "tie-mid",
		CreatedAt: t3,
		UpdatedAt: t3,
		History:   []model.Message{{Role: "user", Text: "1"}, {Role: "assistant", Text: "2"}},
	})
	writeRawSession(t, dir, "ZZZZZZZZZZZZZZZZZZZZZZZZZZ.json", Session{
		ID:        "ZZZZZZZZZZZZZZZZZZZZZZZZZZ",
		Project:   root,
		Stop:      "tie-newest-id",
		CreatedAt: t3,
		UpdatedAt: t3,
		History:   []model.Message{{Role: "user", Text: "1"}, {Role: "assistant", Text: "2"}, {Role: "user", Text: "3"}},
	})
	// Legacy session without CreatedAt/UpdatedAt -> fallback to file ModTime t2
	legacyPath := filepath.Join(dir, "LLLLLLLLLLLLLLLLLLLLLLLLLL.json")
	legacyJSON := `{"ID":"LLLLLLLLLLLLLLLLLLLLLLLLLL","Project":"/project/a","Stop":"legacy","History":[{"role":"user","content":"old"}]}`
	if err := os.WriteFile(legacyPath, []byte(legacyJSON), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(legacyPath, t2, t2); err != nil {
		t.Fatal(err)
	}

	// Foreign project session -> skipped
	writeRawSession(t, dir, "FFFFFFFFFFFFFFFFFFFFFFFFFF.json", Session{
		ID:        "FFFFFFFFFFFFFFFFFFFFFFFFFF",
		Project:   "/project/other",
		Stop:      "foreign",
		UpdatedAt: t3.Add(time.Hour),
	})
	// Corrupted JSON file -> skipped
	if err := os.WriteFile(filepath.Join(dir, "corrupt.json"), []byte("{not-json"), 0600); err != nil {
		t.Fatal(err)
	}
	// Non-JSON file and subdirectory -> skipped
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("ignore"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "subdir.json"), 0700); err != nil {
		t.Fatal(err)
	}

	wantOrder := []string{
		"ZZZZZZZZZZZZZZZZZZZZZZZZZZ",
		"MMMMMMMMMMMMMMMMMMMMMMMMMM",
		"LLLLLLLLLLLLLLLLLLLLLLLLLL",
		"AAAAAAAAAAAAAAAAAAAAAAAAAA",
	}

	summaries, err := ListSummaries(dir, root)
	if err != nil {
		t.Fatalf("ListSummaries failed: %v", err)
	}
	if len(summaries) != len(wantOrder) {
		t.Fatalf("ListSummaries count = %d, want %d: %+v", len(summaries), len(wantOrder), summaries)
	}
	for i, wantID := range wantOrder {
		if summaries[i].ID != wantID {
			t.Errorf("summaries[%d].ID = %q, want %q", i, summaries[i].ID, wantID)
		}
	}
	if summaries[0].Messages != 3 || summaries[1].Messages != 2 || summaries[2].Messages != 1 || summaries[3].Messages != 1 {
		t.Fatalf("unexpected message counts in summaries: %+v", summaries)
	}
	if summaries[2].Stop != "legacy" || !summaries[2].UpdatedAt.IsZero() {
		t.Fatalf("unexpected legacy summary: %+v", summaries[2])
	}

	sessions, err := List(dir, root)
	if err != nil {
		t.Fatalf("List failed: %v", err)
	}
	if len(sessions) != len(wantOrder) {
		t.Fatalf("List count = %d, want %d", len(sessions), len(wantOrder))
	}
	for i, wantID := range wantOrder {
		if sessions[i].ID != wantID {
			t.Errorf("sessions[%d].ID = %q, want %q", i, sessions[i].ID, wantID)
		}
	}
}

func TestListErrorsOnMissingDir(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "does-not-exist")
	if _, err := List(missing, "/repo"); err == nil {
		t.Fatal("expected error from List on missing dir")
	}
	if _, err := ListSummaries(missing, "/repo"); err == nil {
		t.Fatal("expected error from ListSummaries on missing dir")
	}
}

func writeRawSession(t *testing.T, dir, name string, s Session) {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), b, 0600); err != nil {
		t.Fatal(err)
	}
}
