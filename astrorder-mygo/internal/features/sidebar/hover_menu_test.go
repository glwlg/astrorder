package sidebar

import (
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// TestHoverRevealedMoreMenuStaysOpenAfterPointerLeavesRow verifies that clicking
// the hover-revealed "⋮" PopoverMenuButton on either a running session row or a
// project header keeps its popup menu open even after the overlay backdrop drops
// outer.Hovered(), the pointer moves away toward menu items, and live store
// updates trigger re-renders.
func TestHoverRevealedMoreMenuStaysOpenAfterPointerLeavesRow(t *testing.T) {
	ui.TakeTurn(t)
	fixedNow := time.Date(2026, 12, 30, 11, 35, 0, 0, time.UTC)

	st := state.NewStore()
	st.Update(func(s *state.State) {
		s.Connected = true
		s.Agents = map[string]api.Agent{
			"ag-ag": {ID: "ag-ag", Name: "Antigravity", Kind: "antigravity", Status: "ready", ConnectionID: "local"},
		}
		s.Projects = []api.Project{
			{
				ID:           "proj-funcun",
				ProjectID:    "proj-funcun",
				AgentID:      "ag-ag",
				ConnectionID: "local",
				ProjectName:  "Funcun",
				Workspace:    "/work/funcun",
				UpdatedAt:    fixedNow.Format(time.RFC3339),
			},
		}
		s.Sessions = map[string]api.Session{
			api.ScopeKey("ag-ag", "s-run-1"): {
				ID:           "s-run-1",
				AgentID:      "ag-ag",
				Title:        "参考Go项目优化思路",
				ProjectID:    "proj-funcun",
				ProjectName:  "Funcun",
				Workspace:    "/work/funcun",
				ConnectionID: "local",
				Status:       "running",
				UpdatedAt:    fixedNow.Add(-5 * time.Second).Format(time.RFC3339),
			},
		}
	})

	sb := NewSidebar(st, nil, Callbacks{})

	tt := ui.NewTesterWith(func() {
		c := ui.Current()
		st.BindUIContext(c)
		theme.BindWindowTheme(c, st.DarkSig())
		ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(theme.ColorCanvasBg)).Children(func() {
			sb.View()
		})
	}, 960, 820, ui.TesterOptions{Now: fixedNow})
	t.Cleanup(tt.Close)

	// 1. Session row hover -> click "⋮" -> move pointer away + live store updates -> menu must stay open.
	rowRect, ok := tt.Find("参考Go项目优化思路")
	if !ok {
		t.Fatalf("session row not found; texts=%v", tt.Texts())
	}
	tt.MoveTo(ui.Point{X: rowRect.X + rowRect.W/2, Y: rowRect.Y + rowRect.H/2})
	tt.Frame()

	if err := tt.Click("会话操作 参考Go项目优化思路"); err != nil {
		t.Fatalf("click session ⋮ button: %v", err)
	}
	if len(tt.Menu()) == 0 {
		t.Fatalf("expected session popover menu to open after clicking ⋮")
	}

	// Simulate user moving pointer off the row toward the menu AND live frames arriving from a running session.
	tt.MoveTo(ui.Point{X: rowRect.X + rowRect.W/2, Y: rowRect.Y - 40})
	tt.Advance(250 * time.Millisecond)
	st.Update(func(s *state.State) {
		// Trigger a store version bump like a streaming update on the running session.
		sess := s.Sessions[api.ScopeKey("ag-ag", "s-run-1")]
		sess.UpdatedAt = fixedNow.Add(-1 * time.Second).Format(time.RFC3339)
		s.Sessions[api.ScopeKey("ag-ag", "s-run-1")] = sess
	})
	tt.Frame()
	tt.MoveTo(ui.Point{X: 10, Y: 10})
	tt.Advance(250 * time.Millisecond)
	tt.Frame()

	if len(tt.Menu()) == 0 {
		t.Fatalf("session ⋮ menu vanished prematurely after pointer left row / frame update")
	}
	if err := tt.ChooseMenuItem("复制会话 ID"); err != nil {
		t.Fatalf("choose 复制会话 ID from session ⋮ menu: %v (menu=%v)", err, tt.Menu())
	}
	tt.Frame()

	if got := tt.Clipboard(); got != "s-run-1" {
		t.Fatalf("expected clipboard s-run-1, got %q", got)
	}
	if len(tt.Menu()) != 0 {
		t.Fatalf("expected session menu to close after choosing item, still got %v", tt.Menu())
	}
	if sb.openSessMenuKey != "" {
		t.Fatalf("expected openSessMenuKey cleared after close, got %q", sb.openSessMenuKey)
	}

	// 2. Project header hover -> click "⋮" -> move pointer away -> menu must stay open.
	projRect, ok := tt.Find("Funcun")
	if !ok {
		t.Fatalf("project header not found; texts=%v", tt.Texts())
	}
	tt.MoveTo(ui.Point{X: projRect.X + projRect.W/2, Y: projRect.Y + projRect.H/2})
	tt.Frame()

	if err := tt.Click("项目操作 Funcun"); err != nil {
		t.Fatalf("click project ⋮ button: %v", err)
	}
	if len(tt.Menu()) == 0 {
		t.Fatalf("expected project popover menu to open after clicking ⋮")
	}

	// Move pointer completely off the project header and pump extra frames.
	tt.MoveTo(ui.Point{X: 10, Y: 10})
	tt.Advance(250 * time.Millisecond)
	tt.Frame()

	if len(tt.Menu()) == 0 {
		t.Fatalf("project ⋮ menu vanished prematurely after pointer left header")
	}
	if err := tt.ChooseMenuItem("复制项目路径"); err != nil {
		t.Fatalf("choose 复制项目路径 from project ⋮ menu: %v (menu=%v)", err, tt.Menu())
	}
	tt.Frame()

	if got := tt.Clipboard(); got != "/work/funcun" {
		t.Fatalf("expected clipboard /work/funcun, got %q", got)
	}
	if sb.openProjMenuKey != "" {
		t.Fatalf("expected openProjMenuKey cleared after close, got %q", sb.openProjMenuKey)
	}
	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("unexpected untracked signal reads (%d): %v", len(got), got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("unexpected owned signal writes (%d): %v", len(got), got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("unexpected static effects (%d): %v", len(got), got)
	}
}
