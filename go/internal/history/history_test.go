package history

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/AraceaeDai/e-agent/go/sdk/model"
	"github.com/AraceaeDai/e-agent/go/sdk/session"
)

func TestViewNonMutationAndFolding(t *testing.T) {
	q := []model.Message{
		{Role: "user", Text: "first"},
		{Role: "assistant", Calls: []model.Call{{ID: "c1"}}},
		{Role: "tool", ID: "c1", Text: "original tool output"},
		{Role: "user", Text: "second"},
		{Role: "assistant", Calls: []model.Call{{ID: "c2"}}},
		{Role: "tool", ID: "c2", Text: "second tool output"},
	}

	s := &session.Session{
		Folded: map[string]string{
			"c1": "[folded c1]",
			"c2": "[folded c2]",
		},
	}

	got := View(s, q)
	if len(got) != len(q) {
		t.Fatalf("len(got)=%d, want %d", len(got), len(q))
	}
	if got[2].Text != "[folded c1]" || got[5].Text != "[folded c2]" {
		t.Fatalf("expected folded outputs in view, got %q and %q", got[2].Text, got[5].Text)
	}
	if q[2].Text != "original tool output" || q[5].Text != "second tool output" {
		t.Fatalf("View mutated caller slice: %q, %q", q[2].Text, q[5].Text)
	}

	s.Cut = 3
	s.Summary = "summary text"
	got2 := View(s, q)
	if len(got2) != 4 {
		t.Fatalf("len(got2)=%d, want 4", len(got2))
	}
	if got2[0].Role != "assistant" || got2[0].Text != "Earlier conversation summary: summary text" {
		t.Fatalf("unexpected summary message: %+v", got2[0])
	}
	if got2[1].Text != "second" || got2[3].Text != "[folded c2]" {
		t.Fatalf("unexpected tail messages: %+v", got2[1:])
	}
	if q[5].Text != "second tool output" {
		t.Fatalf("View with Cut mutated caller slice: %q", q[5].Text)
	}

	// Cut beyond len(q) should not panic.
	s.Cut = 99
	got3 := View(s, q)
	if len(got3) != 1 || got3[0].Text != "Earlier conversation summary: summary text" {
		t.Fatalf("unexpected view for Cut > len(q): %+v", got3)
	}
}

func TestCompactMultiTurn(t *testing.T) {
	makeSession := func() *session.Session {
		return &session.Session{
			Folded: map[string]string{"old_call": "[folded old]", "new_call": "[folded new]"},
			History: []model.Message{
				{Role: "user", Text: strings.Repeat("old ", 200)},
				{Role: "assistant", Calls: []model.Call{{ID: "old_call"}}},
				{Role: "tool", ID: "old_call", Text: strings.Repeat("a", 500)},
				{Role: "assistant", Text: "done turn 1"},
				{Role: "user", Text: "turn 2"},
				{Role: "assistant", Calls: []model.Call{{ID: "new_call"}}},
				{Role: "tool", ID: "new_call", Text: strings.Repeat("b", 500)},
			},
		}
	}

	t.Run("success_and_prunes_old_folded", func(t *testing.T) {
		s := makeSession()
		saved := 0
		err := Compact(context.Background(), s, func(context.Context, model.Request) (model.Message, error) {
			return model.Message{Role: "assistant", Text: "concise summary"}, nil
		}, func() error {
			saved++
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if saved != 1 || s.Cut != 4 || s.Summary != "concise summary" {
			t.Fatalf("unexpected state: saved=%d cut=%d summary=%q", saved, s.Cut, s.Summary)
		}
		if _, ok := s.Folded["old_call"]; ok {
			t.Fatal("expected old_call folded entry to be pruned")
		}
		if s.Folded["new_call"] != "[folded new]" {
			t.Fatalf("expected new_call folded entry preserved, got %v", s.Folded)
		}
	})

	t.Run("rejects_unusable_summaries", func(t *testing.T) {
		cases := []model.Message{
			{Text: "   "},
			{Text: "brief", Calls: []model.Call{{ID: "bad"}}},
			{Text: strings.Repeat("too long ", 500)},
		}
		for _, reply := range cases {
			s := makeSession()
			saved := false
			err := Compact(context.Background(), s, func(context.Context, model.Request) (model.Message, error) {
				return reply, nil
			}, func() error {
				saved = true
				return nil
			})
			if err == nil {
				t.Fatalf("expected error for reply %+v", reply)
			}
			if saved || s.Cut != 0 || s.Summary != "" {
				t.Fatalf("session modified on rejected summary: saved=%v cut=%d summary=%q", saved, s.Cut, s.Summary)
			}
		}
	})

	t.Run("rollback_on_save_error", func(t *testing.T) {
		s := makeSession()
		wantErr := errors.New("disk full")
		err := Compact(context.Background(), s, func(context.Context, model.Request) (model.Message, error) {
			return model.Message{Text: "short"}, nil
		}, func() error {
			return wantErr
		})
		if !errors.Is(err, wantErr) {
			t.Fatalf("got %v, want %v", err, wantErr)
		}
		if s.Cut != 0 || s.Summary != "" {
			t.Fatalf("state not rolled back: cut=%d summary=%q", s.Cut, s.Summary)
		}
		if s.Folded["old_call"] != "[folded old]" || s.Folded["new_call"] != "[folded new]" {
			t.Fatalf("Folded not rolled back: %v", s.Folded)
		}
	})
}

func TestCompactSingleTurnFallback(t *testing.T) {
	failModel := func(context.Context, model.Request) (model.Message, error) {
		return model.Message{}, errors.New("complete should not be called during single-turn fallback")
	}

	t.Run("folds_older_tools_first_then_most_recent", func(t *testing.T) {
		big1 := strings.Repeat("alpha-", 200) // 1200 bytes
		big2 := strings.Repeat("beta-", 200)  // 1000 bytes
		big3 := strings.Repeat("gamma-", 200) // 1200 bytes
		s := &session.Session{
			History: []model.Message{
				{Role: "user", Text: "investigate"},
				{Role: "assistant", Calls: []model.Call{{ID: "c1"}}},
				{Role: "tool", ID: "c1", Text: big1},
				{Role: "assistant", Calls: []model.Call{{ID: "c2"}}},
				{Role: "tool", ID: "c2", Text: big2},
				{Role: "assistant", Calls: []model.Call{{ID: "c3"}}},
				{Role: "tool", ID: "c3", Text: big3},
			},
		}

		saved := 0
		if err := Compact(context.Background(), s, failModel, func() error { saved++; return nil }); err != nil {
			t.Fatalf("first fallback compact failed: %v", err)
		}
		if saved != 1 {
			t.Fatalf("saved=%d, want 1", saved)
		}
		if !strings.HasPrefix(s.Folded["c1"], "[folded tool output: 1200 bytes] ") {
			t.Fatalf("unexpected c1 folded text: %q", s.Folded["c1"])
		}
		if !strings.HasPrefix(s.Folded["c2"], "[folded tool output: 1000 bytes] ") {
			t.Fatalf("unexpected c2 folded text: %q", s.Folded["c2"])
		}
		if _, ok := s.Folded["c3"]; ok {
			t.Fatalf("expected most recent tool output c3 to remain unfolded on first pass")
		}
		// Underlying history must remain untouched.
		if s.History[2].Text != big1 || s.History[4].Text != big2 || s.History[6].Text != big3 {
			t.Fatal("Compact mutated s.History")
		}
		v := View(s, s.History)
		if v[2].Text != s.Folded["c1"] || v[4].Text != s.Folded["c2"] || v[6].Text != big3 {
			t.Fatalf("unexpected view after first pass: c1=%q c2=%q c3Len=%d", v[2].Text, v[4].Text, len(v[6].Text))
		}

		// Second compact folds the remaining most recent tool output.
		if err := Compact(context.Background(), s, failModel, func() error { saved++; return nil }); err != nil {
			t.Fatalf("second fallback compact failed: %v", err)
		}
		if saved != 2 {
			t.Fatalf("saved=%d, want 2", saved)
		}
		if !strings.HasPrefix(s.Folded["c3"], "[folded tool output: 1200 bytes] ") {
			t.Fatalf("expected c3 folded on second pass, got %q", s.Folded["c3"])
		}

		// Third compact has nothing left to reduce and must fail.
		if err := Compact(context.Background(), s, failModel, func() error { saved++; return nil }); err == nil {
			t.Fatal("expected error when nothing left to fold")
		}
		if saved != 2 {
			t.Fatalf("save should not be called on no-op compact, saved=%d", saved)
		}
	})

	t.Run("single_large_tool_folds_immediately", func(t *testing.T) {
		big := strings.Repeat("汉", 300) // 900 UTF-8 bytes
		s := &session.Session{
			History: []model.Message{
				{Role: "user", Text: "read big utf8"},
				{Role: "assistant", Calls: []model.Call{{ID: "only"}}},
				{Role: "tool", ID: "only", Text: big},
			},
		}
		if err := Compact(context.Background(), s, failModel, func() error { return nil }); err != nil {
			t.Fatalf("single large tool compact failed: %v", err)
		}
		folded := s.Folded["only"]
		if !utf8.ValidString(folded) {
			t.Fatalf("folded output is not valid UTF-8: %q", folded)
		}
		if !strings.HasPrefix(folded, "[folded tool output: 900 bytes] ") || len(folded) >= len(big) {
			t.Fatalf("unexpected folded output (%d bytes): %q", len(folded), folded)
		}
	})

	t.Run("tiny_earlier_tool_falls_through_to_large_latest_tool", func(t *testing.T) {
		big := strings.Repeat("z", 800)
		s := &session.Session{
			History: []model.Message{
				{Role: "user", Text: "work"},
				{Role: "assistant", Calls: []model.Call{{ID: "small"}}},
				{Role: "tool", ID: "small", Text: "ok"},
				{Role: "assistant", Calls: []model.Call{{ID: "large"}}},
				{Role: "tool", ID: "large", Text: big},
			},
		}
		if err := Compact(context.Background(), s, failModel, func() error { return nil }); err != nil {
			t.Fatalf("compact failed: %v", err)
		}
		if _, ok := s.Folded["small"]; ok {
			t.Fatal("small tool output should not be folded")
		}
		if _, ok := s.Folded["large"]; !ok {
			t.Fatal("large tool output should be folded")
		}
	})

	t.Run("noop_error_when_nothing_can_shrink", func(t *testing.T) {
		cases := []*session.Session{
			{History: nil},
			{History: []model.Message{{Role: "user", Text: "hi"}, {Role: "assistant", Text: "hello"}}},
			{History: []model.Message{
				{Role: "user", Text: "hi"},
				{Role: "assistant", Calls: []model.Call{{ID: "c1"}}},
				{Role: "tool", ID: "c1", Text: "short output"},
			}},
		}
		for i, s := range cases {
			called := false
			err := Compact(context.Background(), s, failModel, func() error { called = true; return nil })
			if err == nil {
				t.Fatalf("case %d: expected error", i)
			}
			if called {
				t.Fatalf("case %d: save should not be called", i)
			}
		}
	})

	t.Run("rollback_on_save_failure_preserves_original_folded_map", func(t *testing.T) {
		orig := map[string]string{"prev": "[folded prev]"}
		s := &session.Session{
			Folded: orig,
			History: []model.Message{
				{Role: "user", Text: "go"},
				{Role: "assistant", Calls: []model.Call{{ID: "c1"}}},
				{Role: "tool", ID: "c1", Text: strings.Repeat("x", 1000)},
			},
		}
		wantErr := errors.New("save failed")
		err := Compact(context.Background(), s, failModel, func() error { return wantErr })
		if !errors.Is(err, wantErr) {
			t.Fatalf("got %v, want %v", err, wantErr)
		}
		if len(s.Folded) != 1 || s.Folded["prev"] != "[folded prev]" {
			t.Fatalf("Folded not rolled back cleanly: %v", s.Folded)
		}
		if _, mutated := orig["c1"]; mutated {
			t.Fatal("original Folded map was mutated in place")
		}
	})

	t.Run("folds_current_turn_after_prior_multiturn_cut", func(t *testing.T) {
		s := &session.Session{
			Cut:     2,
			Summary: "earlier work",
			History: []model.Message{
				{Role: "user", Text: "turn 1"},
				{Role: "assistant", Text: "done 1"},
				{Role: "user", Text: "turn 2"},
				{Role: "assistant", Calls: []model.Call{{ID: "t2"}}},
				{Role: "tool", ID: "t2", Text: strings.Repeat("data", 300)},
			},
		}
		if err := Compact(context.Background(), s, failModel, func() error { return nil }); err != nil {
			t.Fatalf("compact failed: %v", err)
		}
		if s.Cut != 2 || s.Summary != "earlier work" {
			t.Fatalf("Cut/Summary altered unexpectedly: cut=%d summary=%q", s.Cut, s.Summary)
		}
		v := View(s, s.History)
		if len(v) != 4 || !strings.Contains(v[0].Text, "earlier work") || !strings.HasPrefix(v[3].Text, "[folded tool output: 1200 bytes] ") {
			t.Fatalf("unexpected view: %+v", v)
		}
	})
}

func TestPruneOlderTools(t *testing.T) {
	t.Run("keeps_recent_N_tools_unfolded_and_subsequent_call_is_noop", func(t *testing.T) {
		big1 := strings.Repeat("one-", 250)   // 1000 bytes
		big2 := strings.Repeat("two-", 250)   // 1000 bytes
		big3 := strings.Repeat("three-", 200) // 1000 bytes
		big4 := strings.Repeat("four-", 250)  // 1000 bytes
		s := &session.Session{
			History: []model.Message{
				{Role: "user", Text: "start"},
				{Role: "assistant", Calls: []model.Call{{ID: "c1"}}},
				{Role: "tool", ID: "c1", Text: big1},
				{Role: "assistant", Calls: []model.Call{{ID: "c2"}}},
				{Role: "tool", ID: "c2", Text: big2},
				{Role: "assistant", Calls: []model.Call{{ID: "c3"}}},
				{Role: "tool", ID: "c3", Text: big3},
				{Role: "assistant", Calls: []model.Call{{ID: "c4"}}},
				{Role: "tool", ID: "c4", Text: big4},
			},
		}

		saved := 0
		pruned, err := PruneOlderTools(s, 2, func() error { saved++; return nil })
		if err != nil || !pruned {
			t.Fatalf("PruneOlderTools = (%v, %v), want (true, nil)", pruned, err)
		}
		if saved != 1 {
			t.Fatalf("saved = %d, want 1", saved)
		}
		if !strings.HasPrefix(s.Folded["c1"], "[folded tool output: 1000 bytes] ") {
			t.Fatalf("expected c1 folded, got %q", s.Folded["c1"])
		}
		if !strings.HasPrefix(s.Folded["c2"], "[folded tool output: 1000 bytes] ") {
			t.Fatalf("expected c2 folded, got %q", s.Folded["c2"])
		}
		if _, ok := s.Folded["c3"]; ok {
			t.Fatal("expected recent tool c3 to stay unfolded")
		}
		if _, ok := s.Folded["c4"]; ok {
			t.Fatal("expected recent tool c4 to stay unfolded")
		}
		// Underlying history must remain untouched.
		if s.History[2].Text != big1 || s.History[4].Text != big2 || s.History[6].Text != big3 || s.History[8].Text != big4 {
			t.Fatal("PruneOlderTools mutated s.History")
		}
		v := View(s, s.History)
		if v[6].Text != big3 || v[8].Text != big4 {
			t.Fatal("expected View to preserve full recent tool outputs c3 and c4")
		}

		// Calling again with same keepRecent is a no-op and must not call save.
		pruned2, err := PruneOlderTools(s, 2, func() error { saved++; return nil })
		if err != nil || pruned2 || saved != 1 {
			t.Fatalf("second PruneOlderTools = (%v, %v), saved=%d; want (false, nil), saved=1", pruned2, err, saved)
		}
	})

	t.Run("negative_keepRecent_clamps_to_zero_and_respects_cut", func(t *testing.T) {
		s := &session.Session{
			Cut:     3,
			Summary: "turn 1 summary",
			History: []model.Message{
				{Role: "user", Text: "turn 1"},
				{Role: "assistant", Calls: []model.Call{{ID: "before_cut"}}},
				{Role: "tool", ID: "before_cut", Text: strings.Repeat("old-", 300)},
				{Role: "user", Text: "turn 2"},
				{Role: "assistant", Calls: []model.Call{{ID: "after_cut"}}},
				{Role: "tool", ID: "after_cut", Text: strings.Repeat("new-", 300)},
			},
		}
		pruned, err := PruneOlderTools(s, -5, nil)
		if err != nil || !pruned {
			t.Fatalf("PruneOlderTools = (%v, %v), want (true, nil)", pruned, err)
		}
		if _, ok := s.Folded["before_cut"]; ok {
			t.Fatal("should not fold tools before Cut")
		}
		if !strings.HasPrefix(s.Folded["after_cut"], "[folded tool output: 1200 bytes] ") {
			t.Fatalf("expected after_cut folded, got %q", s.Folded["after_cut"])
		}
	})

	t.Run("noop_when_nothing_eligible_to_prune", func(t *testing.T) {
		big := strings.Repeat("x", 1000)
		cases := []struct {
			name       string
			s          *session.Session
			keepRecent int
		}{
			{name: "nil_session", s: nil, keepRecent: 1},
			{name: "empty_history", s: &session.Session{}, keepRecent: 0},
			{name: "negative_cut", s: &session.Session{Cut: -1, History: []model.Message{{Role: "tool", ID: "c1", Text: big}}}, keepRecent: 0},
			{name: "cut_at_end", s: &session.Session{Cut: 1, History: []model.Message{{Role: "tool", ID: "c1", Text: big}}}, keepRecent: 0},
			{
				name: "tools_within_keepRecent",
				s: &session.Session{
					History: []model.Message{
						{Role: "tool", ID: "c1", Text: big},
						{Role: "tool", ID: "c2", Text: big},
					},
				},
				keepRecent: 2,
			},
			{
				name: "older_tool_small_while_recent_tool_large",
				s: &session.Session{
					History: []model.Message{
						{Role: "tool", ID: "small_old", Text: "short output"},
						{Role: "tool", ID: "big_recent", Text: big},
					},
				},
				keepRecent: 1,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				called := false
				pruned, err := PruneOlderTools(tc.s, tc.keepRecent, func() error { called = true; return nil })
				if err != nil || pruned || called {
					t.Fatalf("got pruned=%v err=%v saveCalled=%v, want false, nil, false", pruned, err, called)
				}
			})
		}
	})

	t.Run("save_error_rolls_back_without_mutating_original_map", func(t *testing.T) {
		orig := map[string]string{"existing": "[folded existing]"}
		s := &session.Session{
			Folded: orig,
			History: []model.Message{
				{Role: "user", Text: "run"},
				{Role: "assistant", Calls: []model.Call{{ID: "old1"}}},
				{Role: "tool", ID: "old1", Text: strings.Repeat("a", 900)},
				{Role: "assistant", Calls: []model.Call{{ID: "recent1"}}},
				{Role: "tool", ID: "recent1", Text: strings.Repeat("b", 900)},
			},
		}
		wantErr := errors.New("io failure")
		pruned, err := PruneOlderTools(s, 1, func() error { return wantErr })
		if !errors.Is(err, wantErr) || pruned {
			t.Fatalf("got (%v, %v), want (false, %v)", pruned, err, wantErr)
		}
		if len(s.Folded) != 1 || s.Folded["existing"] != "[folded existing]" {
			t.Fatalf("s.Folded not rolled back cleanly: %v", s.Folded)
		}
		if _, mutated := orig["old1"]; mutated {
			t.Fatal("original Folded map was mutated in place")
		}
	})
}
