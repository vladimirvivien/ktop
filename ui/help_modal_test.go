package ui

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
)

func TestHelpModal_RenderAndContext(t *testing.T) {
	tests := []struct {
		name          string
		cfg           HelpModalConfig
		expectBadges  []string
		expectContent []string
	}{
		{
			name: "overview nodes active",
			cfg: HelpModalConfig{
				CurrentPage:  "Overview",
				FocusedPanel: "nodes",
			},
			expectBadges:  []string{"(Active: Nodes)"},
			expectContent: []string{"GENERAL & NAVIGATION", "TABLE SORTING", "FILTERING & COLUMNS"},
		},
		{
			name: "overview pods active",
			cfg: HelpModalConfig{
				CurrentPage:  "Overview",
				FocusedPanel: "pods",
			},
			expectBadges: []string{"(Active: Pods)"},
		},
		{
			name: "overview header active",
			cfg: HelpModalConfig{
				CurrentPage:  "Overview",
				FocusedPanel: "header",
			},
			expectBadges: []string{"(Active: Namespace Header)"},
		},
		{
			name: "pod detail active",
			cfg: HelpModalConfig{
				CurrentPage:  "Pod Detail",
				FocusedPanel: "events",
			},
			expectBadges: []string{"(Active: Pod Detail)"},
		},
		{
			name: "multi-page shortcuts listed",
			cfg: HelpModalConfig{
				CurrentPage:  "Workloads",
				FocusedPanel: "header",
				PageTitles:   []string{"Overview", "Workloads", "Events"},
			},
			expectBadges:  []string{"(Active: Namespace Header)"},
			expectContent: []string{"Keys 1-3", "Switch page (Overview, Workloads, Events)", "< or >", "Previous / next page"},
		},
		{
			name: "detail columns and expand shortcuts listed",
			cfg: HelpModalConfig{
				CurrentPage:  "Node Detail",
				FocusedPanel: "detail",
			},
			expectBadges: []string{"(Active: Node Detail)"},
			expectContent: []string{
				"Expand / restore focused table, detail panel, or logs",
				"Switch detail column",
				"Open object YAML or container spec",
				"Stream logs",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			modal := NewHelpModal(tt.cfg)
			if modal.GetRootView() == nil {
				t.Fatalf("expected non-nil root view")
			}
			if modal.GetFocusPrimitive() == nil {
				t.Fatalf("expected non-nil focus primitive")
			}

			text := modal.textView.GetText(true)
			for _, badge := range tt.expectBadges {
				if !strings.Contains(text, badge) {
					t.Errorf("expected text to contain badge %q, but was: %s", badge, text)
				}
			}
			for _, content := range tt.expectContent {
				if !strings.Contains(text, content) {
					t.Errorf("expected text to contain %q, but was: %s", content, text)
				}
			}
		})
	}
}

func TestHelpModal_HandleInput(t *testing.T) {
	tests := []struct {
		name        string
		event       *tcell.EventKey
		expectClose bool
	}{
		{
			name:        "escape closes",
			event:       tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone),
			expectClose: true,
		},
		{
			name:        "enter closes",
			event:       tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone),
			expectClose: true,
		},
		{
			name:        "F1 closes",
			event:       tcell.NewEventKey(tcell.KeyF1, 0, tcell.ModNone),
			expectClose: true,
		},
		{
			name:        "question mark closes",
			event:       tcell.NewEventKey(tcell.KeyRune, '?', tcell.ModNone),
			expectClose: true,
		},
		{
			name:        "q closes",
			event:       tcell.NewEventKey(tcell.KeyRune, 'q', tcell.ModNone),
			expectClose: true,
		},
		{
			name:        "unhandled key does not close",
			event:       tcell.NewEventKey(tcell.KeyRune, 'x', tcell.ModNone),
			expectClose: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			closed := false
			modal := NewHelpModal(HelpModalConfig{
				OnClose: func() {
					closed = true
				},
			})

			res := modal.HandleInput(tt.event)
			if tt.expectClose {
				if !closed {
					t.Errorf("expected modal to close for event %v", tt.event)
				}
				if res != nil {
					t.Errorf("expected event to be consumed (nil), got %v", res)
				}
			} else {
				if closed {
					t.Errorf("did not expect modal to close for event %v", tt.event)
				}
				if res == nil {
					t.Errorf("expected unhandled event to pass through, got nil")
				}
			}
		})
	}
}

func TestHelpModal_DarkAndMonochromeThemes(t *testing.T) {
	t.Cleanup(func() {
		_, _ = ResolveAndApplyTheme("dark", "truecolor")
	})

	for _, tc := range []struct {
		theme string
		mode  string
	}{
		{theme: "dark", mode: "truecolor"},
		{theme: "monochrome", mode: "none"},
	} {
		t.Run(tc.theme, func(t *testing.T) {
			if _, err := ResolveAndApplyTheme(tc.theme, tc.mode); err != nil {
				t.Fatalf("ResolveAndApplyTheme(%q, %q) failed: %v", tc.theme, tc.mode, err)
			}
			modal := NewHelpModal(HelpModalConfig{
				CurrentPage:  "Node Detail",
				FocusedPanel: "detail",
			})
			text := modal.textView.GetText(true)
			for _, want := range []string{
				"(Active: Node Detail)",
				"Expand / restore focused detail panel, table, or logs",
				"Switch detail column",
				"Open object YAML or container spec",
			} {
				if !strings.Contains(text, want) {
					t.Fatalf("expected %q in %s theme help modal, got:\n%s", want, tc.theme, text)
				}
			}
		})
	}
}
