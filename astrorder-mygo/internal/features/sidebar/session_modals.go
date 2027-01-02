package sidebar

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// --- Shared Modal Helpers ---

func renderModalCheckboxRow(p theme.Palette, key string, checked, disabled, danger bool, label string, onToggle func(bool)) {
	boxBg := p.CardBg
	boxBorder := p.BorderStrong
	if checked {
		if danger {
			boxBg = p.Red
			boxBorder = p.Red
		} else {
			boxBg = p.Orange
			boxBorder = p.Orange
		}
	}
	fg := p.Ink
	if danger {
		fg = p.Red
	}
	if disabled {
		fg = p.Subtle
	}
	attrs := []style.Attr{
		style.Width(style.Fill),
		style.Padding(4, 6),
		style.Gap(8),
		style.Radius(6),
		style.Align(style.Center),
		style.Justify(style.Start),
	}
	if !disabled {
		attrs = append(attrs,
			style.Cursor(style.CursorPointer),
			style.Hover(style.Background(p.CardHover)),
		)
	}
	row := ui.ButtonBase().Key(key).
		Style(attrs...).
		Checked(checked).
		Disabled(disabled).
		Label(label).
		OnClick(func() {
			if !disabled && onToggle != nil {
				onToggle(!checked)
			}
		})
	row.Children(func() {
		ui.Box().
			Style(style.Width(15), style.Height(15), style.Radius(4), style.Background(boxBg), style.BorderWidth(1.2), style.BorderColor(boxBorder), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).
			Children(func() {
				if checked {
					if ic := theme.Icon("check"); ic != nil {
						ui.Icon(ic).Style(style.FontSize(10.5), style.TextColor(style.Hex("#FFFFFF")))
					}
				}
			})
		ui.Text(label).Style(style.FontSize(12), style.TextColor(fg), style.Grow(1), style.MinWidth(0))
	})
}

func randomOperationID(prefix string) string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%s-%d-%s", prefix, time.Now().UnixMilli(), hex.EncodeToString(b[:]))
}

func (s *Sidebar) selectCreatedSession(created api.Session) {
	if created.ID == "" || created.AgentID == "" {
		return
	}
	s.store.UpsertSession(created)
	s.store.SetActiveSession(created.AgentID, created.ID)
	if s.cb.OnSelectSession != nil {
		s.cb.OnSelectSession(created.AgentID, created.ID)
	}
}

// --- Direct Fork & Context Branch Actions ---

func (s *Sidebar) forkSessionChatBranch(sess api.Session) {
	if s.client == nil || sess.ID == "" || sess.AgentID == "" {
		return
	}
	s.forkBusyMu.Lock()
	if s.forkBusy {
		s.forkBusyMu.Unlock()
		return
	}
	s.forkBusy = true
	s.forkBusyMu.Unlock()

	go func() {
		defer func() {
			s.forkBusyMu.Lock()
			s.forkBusy = false
			s.forkBusyMu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		created, err := s.client.ForkSession(ctx, sess.ID, api.ForkSessionRequest{
			AgentID:        sess.AgentID,
			CreateWorktree: false,
		})
		if err != nil {
			s.store.PushToast("创建聊天分支失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
			s.requestModalRepaint()
			return
		}
		s.selectCreatedSession(created)
		s.store.PushToast("已创建聊天分支", state.ToastSuccess, 2500*time.Millisecond)
		s.requestModalRepaint()
	}()
}

func (s *Sidebar) contextBranchSession(sess api.Session) {
	if s.client == nil || sess.ID == "" || sess.AgentID == "" {
		return
	}
	s.forkBusyMu.Lock()
	if s.forkBusy {
		s.forkBusyMu.Unlock()
		return
	}
	s.forkBusy = true
	s.forkBusyMu.Unlock()

	go func() {
		defer func() {
			s.forkBusyMu.Lock()
			s.forkBusy = false
			s.forkBusyMu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		created, err := s.client.BranchSessionWithContext(ctx, sess.ID, api.ContextBranchRequest{
			AgentID: sess.AgentID,
		})
		if err != nil {
			s.store.PushToast("创建续写会话失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
			s.requestModalRepaint()
			return
		}
		s.selectCreatedSession(created)
		s.store.PushToast("已创建续写新对话", state.ToastSuccess, 2500*time.Millisecond)
		s.requestModalRepaint()
	}()
}

// =========================================================================
// 1. ForkWorktreeDialog (1:1 frontend/src/components/ForkWorktreeDialog.tsx)
// =========================================================================

type forkWtModalState struct {
	mu sync.Mutex

	open             bool
	epoch            int
	syncEpoch        uint64
	session          api.Session
	useContextBranch bool

	branchName     string
	title          string
	baseRef        string
	layout         string // "inside" | "sibling"
	worktreePath   string
	pathCustomized bool
	copyFiles      map[string]bool

	loadingRepo bool
	repoInfo    *api.GitWorktreesResponse
	probeSeq    uint64

	submitting  bool
	submitError string
}

// OpenForkWorktreeDialog opens the native Braun ForkWorktreeDialog for sess.
func (s *Sidebar) OpenForkWorktreeDialog(sess api.Session) {
	var ag api.Agent
	var hasAg bool
	s.store.Read(func(st *state.State) {
		ag, hasAg = st.Agents[sess.AgentID]
	})
	useCtxBranch := hasAg && canonicalAgentKind(ag.Kind) != "codex"
	branch := defaultGeneratedWorktreeBranch("branch")
	wtPath := ""
	if strings.TrimSpace(sess.Workspace) != "" {
		wtPath = computeWorktreePath(sess.Workspace, branch, "inside", "", "")
	}

	s.forkWt.mu.Lock()
	s.forkWt.open = true
	s.forkWt.epoch++
	s.forkWt.syncEpoch++
	s.forkWt.session = sess
	s.forkWt.useContextBranch = useCtxBranch
	s.forkWt.branchName = branch
	s.forkWt.title = ""
	s.forkWt.baseRef = ""
	s.forkWt.layout = "inside"
	s.forkWt.worktreePath = wtPath
	s.forkWt.pathCustomized = false
	s.forkWt.copyFiles = make(map[string]bool)
	s.forkWt.repoInfo = nil
	s.forkWt.loadingRepo = s.client != nil && strings.TrimSpace(sess.Workspace) != ""
	s.forkWt.submitting = false
	s.forkWt.submitError = ""
	s.forkWt.probeSeq++
	seq := s.forkWt.probeSeq
	s.forkWt.mu.Unlock()

	s.requestModalRepaint()

	if s.client != nil && strings.TrimSpace(sess.Workspace) != "" {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			info, err := s.client.ListGitWorktreesWithStatus(ctx, sess.Workspace, sess.ID, sess.ConnectionID, false)
			s.forkWt.mu.Lock()
			if seq != s.forkWt.probeSeq {
				s.forkWt.mu.Unlock()
				return
			}
			s.forkWt.loadingRepo = false
			if err == nil && info.IsGitRepo {
				cp := info
				s.forkWt.repoInfo = &cp
				if s.forkWt.baseRef == "" {
					if cp.CurrentBranch != "" {
						s.forkWt.baseRef = cp.CurrentBranch
					} else {
						s.forkWt.baseRef = cp.DefaultBranch
					}
				}
				effRoot := cp.MainWorkspace
				if effRoot == "" {
					effRoot = sess.Workspace
				}
				if !s.forkWt.pathCustomized {
					s.forkWt.worktreePath = computeWorktreePath(effRoot, s.forkWt.branchName, s.forkWt.layout, cp.DefaultSiblingBase, cp.DefaultInsideBase)
				}
				for _, f := range cp.CopyableFiles {
					s.forkWt.copyFiles[f.Path] = true
				}
				s.forkWt.syncEpoch++
			}
			s.forkWt.mu.Unlock()
			s.requestModalRepaint()
		}()
	}
}

// ForkWorktreeDialogOpen reports whether the ForkWorktreeDialog modal is open.
func (s *Sidebar) ForkWorktreeDialogOpen() bool {
	s.forkWt.mu.Lock()
	defer s.forkWt.mu.Unlock()
	return s.forkWt.open
}

func (s *Sidebar) submitForkWorktree() {
	s.forkWt.mu.Lock()
	if s.forkWt.submitting || strings.TrimSpace(s.forkWt.branchName) == "" {
		s.forkWt.mu.Unlock()
		return
	}
	sess := s.forkWt.session
	useCtx := s.forkWt.useContextBranch
	branch := strings.TrimSpace(s.forkWt.branchName)
	title := strings.TrimSpace(s.forkWt.title)
	wtPath := strings.TrimSpace(s.forkWt.worktreePath)
	baseRef := strings.TrimSpace(s.forkWt.baseRef)
	layout := s.forkWt.layout
	var copyList []string
	for fp, on := range s.forkWt.copyFiles {
		if on {
			copyList = append(copyList, fp)
		}
	}
	sort.Strings(copyList)
	s.forkWt.submitting = true
	s.forkWt.submitError = ""
	s.forkWt.mu.Unlock()
	s.requestModalRepaint()

	if s.client == nil {
		s.forkWt.mu.Lock()
		s.forkWt.submitting = false
		s.forkWt.submitError = "未连接到后端服务"
		s.forkWt.mu.Unlock()
		s.requestModalRepaint()
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var created api.Session
		var err error
		if useCtx {
			created, err = s.client.BranchSessionWithContext(ctx, sess.ID, api.ContextBranchRequest{
				AgentID:           sess.AgentID,
				Title:             title,
				CreateWorktree:    true,
				WorktreeBranch:    branch,
				WorktreePath:      wtPath,
				WorktreeBaseRef:   baseRef,
				WorktreeLayout:    layout,
				WorktreeCopyFiles: copyList,
			})
		} else {
			created, err = s.client.ForkSession(ctx, sess.ID, api.ForkSessionRequest{
				AgentID:           sess.AgentID,
				Title:             title,
				CreateWorktree:    true,
				WorktreeBranch:    branch,
				WorktreePath:      wtPath,
				WorktreeBaseRef:   baseRef,
				WorktreeLayout:    layout,
				WorktreeCopyFiles: copyList,
			})
		}
		if err != nil {
			s.forkWt.mu.Lock()
			s.forkWt.submitting = false
			s.forkWt.submitError = err.Error()
			s.forkWt.mu.Unlock()
			s.store.PushToast("创建工作树分支失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
			s.requestModalRepaint()
			return
		}
		s.forkWt.mu.Lock()
		s.forkWt.submitting = false
		s.forkWt.open = false
		s.forkWt.mu.Unlock()
		s.selectCreatedSession(created)
		msg := "已在新工作树中创建聊天分支"
		if useCtx {
			msg = "已在新工作树中创建交接会话"
		}
		s.store.PushToast(msg, state.ToastSuccess, 3*time.Second)
		s.requestModalRepaint()
	}()
}

func forkWtRepoBases(sess api.Session, repoInfo *api.GitWorktreesResponse) (effRoot, siblingBase, insideBase string) {
	effRoot = sess.Workspace
	if repoInfo != nil {
		if repoInfo.MainWorkspace != "" {
			effRoot = repoInfo.MainWorkspace
		}
		siblingBase = repoInfo.DefaultSiblingBase
		insideBase = repoInfo.DefaultInsideBase
	}
	return effRoot, siblingBase, insideBase
}

func (s *Sidebar) renderForkWorktreeModal() {
	isOpen := func() bool {
		s.forkWt.mu.Lock()
		defer s.forkWt.mu.Unlock()
		return s.forkWt.open
	}
	canDismiss := func() bool {
		s.forkWt.mu.Lock()
		defer s.forkWt.mu.Unlock()
		return !s.forkWt.submitting
	}
	onDismiss := func() {
		s.forkWt.mu.Lock()
		if !s.forkWt.submitting {
			s.forkWt.open = false
		}
		s.forkWt.mu.Unlock()
	}

	renderBraunDialog(s.modalRev(), isOpen, canDismiss, onDismiss, func(backdrop, panel ui.Element) {
		brSig := syncTextSignal(s.modalRev(), func() (string, uint64) {
			s.forkWt.mu.Lock()
			defer s.forkWt.mu.Unlock()
			return s.forkWt.branchName, s.forkWt.syncEpoch
		})
		titleSig := syncTextSignal(s.modalRev(), func() (string, uint64) {
			s.forkWt.mu.Lock()
			defer s.forkWt.mu.Unlock()
			return s.forkWt.title, s.forkWt.syncEpoch
		})
		baseSig := syncTextSignal(s.modalRev(), func() (string, uint64) {
			s.forkWt.mu.Lock()
			defer s.forkWt.mu.Unlock()
			return s.forkWt.baseRef, s.forkWt.syncEpoch
		})
		pathSig := syncTextSignal(s.modalRev(), func() (string, uint64) {
			s.forkWt.mu.Lock()
			defer s.forkWt.mu.Unlock()
			return s.forkWt.worktreePath, s.forkWt.syncEpoch
		})

		isSubmitting := ui.NewMemo(func() bool {
			s.modalRev().Track()
			s.forkWt.mu.Lock()
			defer s.forkWt.mu.Unlock()
			return s.forkWt.submitting
		})
		canSubmit := ui.NewMemo(func() bool {
			return !isSubmitting.Get() && strings.TrimSpace(brSig.Get()) != ""
		})
		modalTitle := ui.NewMemo(func() string {
			s.modalRev().Track()
			s.forkWt.mu.Lock()
			useCtx := s.forkWt.useContextBranch
			s.forkWt.mu.Unlock()
			if useCtx {
				return "在新工作树中新建交接会话"
			}
			return "在新工作树中创建聊天分支"
		})

		s.forkWt.mu.Lock()
		epoch := s.forkWt.epoch
		s.forkWt.mu.Unlock()

		backdrop.Style(style.Background(func() style.Color {
			return s.modalPalette().OverlayBackdrop
		}))
		panel.Key("fork-wt-dialog").
			Label(modalTitle).
			Style(
				style.Width(456),
				style.Padding(18),
				style.Gap(11),
				style.Radius(12),
				style.BorderWidth(1),
				style.Dynamic(func() style.Attr {
					p := s.modalPalette()
					return style.Of(
						style.Background(p.CardBg),
						style.BorderColor(p.BorderStrong),
						style.Shadow(modalPanelShadow(p.Dark)),
					)
				}),
			)

		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
			ui.Text(modalTitle).Style(
				style.FontSize(14.5),
				style.FontWeight(650),
				style.TextColor(func() style.Color { return s.modalPalette().Ink }),
			)
			ui.ButtonBase().Key("fork-wt-close").
				Style(
					style.Width(26),
					style.Height(26),
					style.Radius(6),
					style.Align(style.Center),
					style.Justify(style.Center),
					style.Cursor(style.CursorPointer),
					style.Hover(style.Background(theme.ColorCardHover)),
				).
				Label("关闭分叉弹窗").
				Disabled(isSubmitting).
				OnClick(func() {
					s.forkWt.mu.Lock()
					if !s.forkWt.submitting {
						s.forkWt.open = false
					}
					s.forkWt.mu.Unlock()
					s.bumpModal()
				}).
				Children(func() {
					if ic := theme.Icon("x"); ic != nil {
						ui.Icon(ic).Style(
							style.FontSize(14),
							style.TextColor(func() style.Color { return s.modalPalette().Muted }),
						)
					}
				})
		})

		ui.Dynamic(func() {
			s.modalRev().Track()
			p := s.modalPalette()
			s.forkWt.mu.Lock()
			sessWS := s.forkWt.session.Workspace
			useCtx := s.forkWt.useContextBranch
			s.forkWt.mu.Unlock()

			if sessWS != "" {
				ui.Text("源工作区："+sessWS).Style(style.FontSize(11), style.Font("monospace"), style.TextColor(p.Muted))
			}
			if useCtx {
				ui.Text("将在独立 Git Worktree 中创建新会话，并携带当前会话的本地上下文摘要，不影响原会话与主目录。").
					Style(style.FontSize(11.5), style.TextColor(p.Muted))
			}
		})

		// Branch name input
		ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
			ui.Text("分支名称").Style(
				style.FontSize(12),
				style.FontWeight(600),
				style.TextColor(func() style.Color { return s.modalPalette().Ink }),
			)
			ui.TextInput(brSig).
				Placeholder("如 feature/my-branch").
				OnChange(func() {
					val := brSig.Peek()
					var nextPath string
					var updatePath bool
					s.forkWt.mu.Lock()
					s.forkWt.branchName = val
					if !s.forkWt.pathCustomized {
						effRoot, siblingBase, insideBase := forkWtRepoBases(s.forkWt.session, s.forkWt.repoInfo)
						if effRoot != "" {
							nextPath = computeWorktreePath(effRoot, strings.TrimSpace(val), s.forkWt.layout, siblingBase, insideBase)
							s.forkWt.worktreePath = nextPath
							updatePath = true
						}
					}
					s.forkWt.mu.Unlock()
					if updatePath && pathSig.Peek() != nextPath {
						pathSig.Set(nextPath)
					}
				}).
				Key(fmt.Sprintf("fork-wt-br-%d", epoch)).
				Style(style.Width(style.Fill)).
				Label("分叉分支名称").
				Disabled(isSubmitting)
		})

		// Optional title
		ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
			ui.Text("会话标题（可选）").Style(
				style.FontSize(12),
				style.FontWeight(600),
				style.TextColor(func() style.Color { return s.modalPalette().Ink }),
			)
			ui.TextInput(titleSig).
				Placeholder("留空则自动命名为「原会话 (分叉)」").
				OnChange(func() {
					val := titleSig.Peek()
					s.forkWt.mu.Lock()
					s.forkWt.title = val
					s.forkWt.mu.Unlock()
				}).
				Key(fmt.Sprintf("fork-wt-title-%d", epoch)).
				Style(style.Width(style.Fill)).
				Label("分叉会话标题").
				Disabled(isSubmitting)
		})

		// Base branch select (when repo branches available)
		hasBranches := ui.NewMemo(func() bool {
			s.modalRev().Track()
			s.forkWt.mu.Lock()
			defer s.forkWt.mu.Unlock()
			return s.forkWt.repoInfo != nil && len(s.forkWt.repoInfo.Branches) > 0
		})
		ui.Show(hasBranches, func() {
			ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
				ui.Text("基于分支（基线）").Style(
					style.FontSize(12),
					style.FontWeight(600),
					style.TextColor(func() style.Color { return s.modalPalette().Ink }),
				)
				sel := ui.SelectBase(baseSig)
				sel.Trigger.Key("fork-wt-base-sel").
					Style(
						style.Width(style.Fill),
						style.Height(30),
						style.Padding(0, 10),
						style.Radius(7),
						style.Background(func() style.Color { return s.modalPalette().WellBg }),
						style.BorderWidth(1),
						style.BorderColor(func() style.Color { return s.modalPalette().Border }),
						style.Align(style.Center),
						style.Justify(style.SpaceBetween),
						style.Cursor(style.CursorPointer),
					).
					Label("选择基线分支").
					Disabled(isSubmitting).
					OnChange(func() {
						val := baseSig.Peek()
						s.forkWt.mu.Lock()
						s.forkWt.baseRef = val
						s.forkWt.mu.Unlock()
					}).
					Children(func() {
						ui.Text(func() string {
							if v := baseSig.Get(); v != "" {
								return v
							}
							return "默认当前 HEAD"
						}).Style(
							style.FontSize(12),
							style.Font("monospace"),
							style.TextColor(func() style.Color { return s.modalPalette().Ink }),
							style.SingleLine(true),
							style.Grow(1),
							style.MinWidth(0),
						)
						if ic := theme.Icon("chevron-down"); ic != nil {
							ui.Icon(ic).Style(
								style.FontSize(12),
								style.TextColor(func() style.Color { return s.modalPalette().Muted }),
								style.NoShrink(true),
							)
						}
					})
				sel.Popup(func(pop ui.Element) {
					pop.Style(
						style.Padding(4),
						style.Radius(8),
						style.Background(func() style.Color { return s.modalPalette().CardBg }),
						style.BorderWidth(1),
						style.BorderColor(func() style.Color { return s.modalPalette().BorderStrong }),
						style.MaxHeight(200),
						style.Overflow(style.Scroll),
					)
					s.forkWt.mu.Lock()
					var branches []api.GitWorktreeBranch
					if s.forkWt.repoInfo != nil {
						branches = append(branches, s.forkWt.repoInfo.Branches...)
					}
					s.forkWt.mu.Unlock()
					for _, b := range branches {
						lbl := b.Name
						if b.IsCurrent {
							lbl += "（当前）"
						}
						sel.Item(b.Name).
							Label(lbl).
							Style(
								style.Padding(6, 9),
								style.Radius(6),
								style.Cursor(style.CursorPointer),
								style.Hover(style.Background(theme.ColorCardHover)),
								style.Focused(style.Background(theme.ColorCardHover)),
							).
							Children(func() {
								ui.Text(lbl).Style(
									style.FontSize(12),
									style.Font("monospace"),
									style.TextColor(func() style.Color { return s.modalPalette().Ink }),
									style.SingleLine(true),
								)
							})
					}
				})
			})
		})

		// Directory layout segmented toggle
		ui.Dynamic(func() {
			s.modalRev().Track()
			p := s.modalPalette()
			s.forkWt.mu.Lock()
			layout := s.forkWt.layout
			submitting := s.forkWt.submitting
			s.forkWt.mu.Unlock()

			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
				ui.Text("目录策略").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(p.Ink))
				ui.Row().Style(style.Gap(4), style.Padding(2), style.Radius(8), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.Border)).Children(func() {
					layouts := []struct{ id, label string }{
						{"inside", "仓内 .worktrees/"},
						{"sibling", "同级 -worktrees/"},
					}
					for _, opt := range layouts {
						optID := opt.id
						optLbl := opt.label
						active := layout == optID
						attrs := []style.Attr{
							style.Height(24),
							style.Padding(0, 9),
							style.Radius(6),
							style.Align(style.Center),
							style.Cursor(style.CursorPointer),
						}
						if active {
							attrs = append(attrs, style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong))
						} else if !submitting {
							attrs = append(attrs, style.Hover(style.Background(p.CardHover)))
						}
						btn := ui.ButtonBase().Key("fork-wt-layout-" + optID).
							Style(attrs...).
							Label(optLbl).
							Disabled(submitting).
							OnClick(func() {
								if submitting {
									return
								}
								s.forkWt.mu.Lock()
								s.forkWt.layout = optID
								if !s.forkWt.pathCustomized {
									effRoot, siblingBase, insideBase := forkWtRepoBases(s.forkWt.session, s.forkWt.repoInfo)
									if effRoot != "" {
										s.forkWt.worktreePath = computeWorktreePath(effRoot, strings.TrimSpace(s.forkWt.branchName), optID, siblingBase, insideBase)
										s.forkWt.syncEpoch++
									}
								}
								s.forkWt.mu.Unlock()
								s.bumpModal()
							})
						btn.Children(func() {
							fg := p.Muted
							if active {
								fg = p.Ink
							}
							ui.Text(optLbl).Style(style.FontSize(11), style.TextColor(fg), style.SingleLine(true))
						})
					}
				})
			})
		})

		// Worktree path input
		ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
			ui.Text("工作树目录").Style(
				style.FontSize(12),
				style.FontWeight(600),
				style.TextColor(func() style.Color { return s.modalPalette().Ink }),
			)
			ui.TextInput(pathSig).
				Placeholder("自动生成或手动指定目录").
				OnChange(func() {
					val := pathSig.Peek()
					s.forkWt.mu.Lock()
					s.forkWt.pathCustomized = true
					s.forkWt.worktreePath = val
					s.forkWt.mu.Unlock()
				}).
				Key(fmt.Sprintf("fork-wt-path-%d", epoch)).
				Style(style.Width(style.Fill)).
				Label("工作树目录路径").
				Disabled(isSubmitting)
		})

		// Copyable ignored files checkboxes & submit error
		ui.Dynamic(func() {
			s.modalRev().Track()
			p := s.modalPalette()
			s.forkWt.mu.Lock()
			repoInfo := s.forkWt.repoInfo
			copyFiles := make(map[string]bool, len(s.forkWt.copyFiles))
			for k, v := range s.forkWt.copyFiles {
				copyFiles[k] = v
			}
			submitting := s.forkWt.submitting
			submitErr := s.forkWt.submitError
			s.forkWt.mu.Unlock()

			if repoInfo != nil && len(repoInfo.CopyableFiles) > 0 {
				ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
					ui.Text("同步本地忽略配置").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(p.Ink))
					for _, f := range repoInfo.CopyableFiles {
						fp := f.Path
						checked := copyFiles[fp]
						renderModalCheckboxRow(p, "fork-wt-cf-"+fp, checked, submitting, false, fp, func(next bool) {
							s.forkWt.mu.Lock()
							if next {
								s.forkWt.copyFiles[fp] = true
							} else {
								delete(s.forkWt.copyFiles, fp)
							}
							s.forkWt.mu.Unlock()
							s.bumpModal()
						})
					}
				})
			}

			if submitErr != "" {
				ui.Text(submitErr).Style(style.FontSize(11.5), style.TextColor(p.Red))
			}
		})

		// Footer buttons
		ui.Row().Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(8), style.Margin(4, 0, 0, 0)).Children(func() {
			ui.ButtonBase().Key("fork-wt-cancel").
				Style(
					style.Height(30),
					style.Padding(0, 12),
					style.Radius(7),
					style.Background(func() style.Color { return s.modalPalette().CardBg }),
					style.BorderWidth(1),
					style.BorderColor(func() style.Color { return s.modalPalette().Border }),
					style.Align(style.Center),
					style.Cursor(style.CursorPointer),
					style.Hover(style.Background(theme.ColorCardHover)),
				).
				Label("取消分叉").
				Disabled(isSubmitting).
				OnClick(func() {
					s.forkWt.mu.Lock()
					if !s.forkWt.submitting {
						s.forkWt.open = false
					}
					s.forkWt.mu.Unlock()
					s.bumpModal()
				}).
				Children(func() {
					ui.Text("取消").Style(
						style.FontSize(12),
						style.TextColor(func() style.Color { return s.modalPalette().Ink }),
					)
				})

			ui.ButtonBase().Key("fork-wt-submit").
				Style(
					style.Height(30),
					style.Padding(0, 14),
					style.Radius(7),
					style.Background(func() style.Color { return s.modalPalette().Orange }),
					style.Align(style.Center),
					style.Cursor(style.CursorPointer),
					style.Disabled(style.Opacity(0.5)),
				).
				Label("确认创建分叉").
				Disabled(func() bool { return !canSubmit.Get() }).
				OnClick(func() {
					if canSubmit.Peek() {
						s.submitForkWorktree()
					}
				}).
				Children(func() {
					ui.Text(func() string {
						if isSubmitting.Get() {
							return "创建中…"
						}
						return "创建分支"
					}).Style(
						style.FontSize(12),
						style.FontWeight(600),
						style.TextColor(func() style.Color { return s.modalPalette().SubmitInk }),
					)
				})
		})
	})
}

// =========================================================================
// 2. HandoffDialog (1:1 frontend/src/components/HandoffDialog.tsx)
// =========================================================================

type handoffModalState struct {
	mu sync.Mutex

	open      bool
	epoch     int
	syncEpoch uint64
	source    api.Session
	targets   []api.Agent

	agentID       string
	models        []api.ModelChoice
	groupedModels []state.ModelGroup
	modelKey      string
	effort        string
	loadingModels bool
	modelError    string
	modelSeq      uint64

	archiveSource    bool
	sourceSchedules  []api.SessionSchedule
	schedulesLoaded  bool
	migrateSchedules bool
	schedSeq         uint64

	submitting  bool
	operationID string
	submitError string
}

// OpenHandoffDialog opens the native Braun HandoffDialog ("转交会话" / "交接会话").
func (s *Sidebar) OpenHandoffDialog(sess api.Session) {
	agents := make(map[string]api.Agent)
	enabledPlugins := make(map[string]bool)
	var allSessions []api.Session
	s.store.Read(func(st *state.State) {
		for k, v := range st.Agents {
			agents[k] = v
		}
		for k, v := range st.EnabledPlugins {
			enabledPlugins[k] = v
		}
		for _, item := range st.Sessions {
			allSessions = append(allSessions, item)
		}
	})

	targets := sessionHandoffTargets(sess, agents, enabledPlugins)
	initialAgentID := ""
	for _, ag := range targets {
		if ag.ID == sess.AgentID {
			initialAgentID = ag.ID
			break
		}
	}
	if initialAgentID == "" && len(targets) > 0 {
		initialAgentID = targets[0].ID
	}

	s.handoff.mu.Lock()
	s.handoff.open = true
	s.handoff.epoch++
	s.handoff.syncEpoch++
	s.handoff.source = sess
	s.handoff.targets = targets
	s.handoff.agentID = initialAgentID
	s.handoff.models = nil
	s.handoff.groupedModels = nil
	s.handoff.modelKey = ""
	s.handoff.effort = ""
	s.handoff.loadingModels = false
	s.handoff.modelError = ""
	s.handoff.archiveSource = true
	s.handoff.sourceSchedules = nil
	s.handoff.schedulesLoaded = s.client == nil
	s.handoff.migrateSchedules = true
	s.handoff.submitting = false
	s.handoff.operationID = ""
	s.handoff.submitError = ""
	s.handoff.schedSeq++
	schedSeq := s.handoff.schedSeq
	s.handoff.mu.Unlock()

	s.requestModalRepaint()

	if s.client != nil {
		// Probe source schedules
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			items, err := s.client.ListSessionSchedules(ctx, sess.ID, sess.AgentID)
			s.handoff.mu.Lock()
			if schedSeq == s.handoff.schedSeq {
				s.handoff.schedulesLoaded = true
				if err == nil {
					s.handoff.sourceSchedules = items
				}
			}
			s.handoff.mu.Unlock()
			s.requestModalRepaint()
		}()

		if initialAgentID != "" {
			s.loadHandoffModels(initialAgentID, allSessions)
		}
	}
}

// HandoffDialogOpen reports whether the HandoffDialog modal is currently open.
func (s *Sidebar) HandoffDialogOpen() bool {
	s.handoff.mu.Lock()
	defer s.handoff.mu.Unlock()
	return s.handoff.open
}

func (s *Sidebar) loadHandoffModels(targetAgentID string, sessions []api.Session) {
	if s.client == nil || strings.TrimSpace(targetAgentID) == "" {
		return
	}
	s.handoff.mu.Lock()
	var targetAg api.Agent
	for _, ag := range s.handoff.targets {
		if ag.ID == targetAgentID {
			targetAg = ag
			break
		}
	}
	src := s.handoff.source
	isAgy := canonicalAgentKind(targetAg.Kind) == "antigravity"
	canProbe := isAgy || canonicalAgentKind(targetAg.Kind) == "codex"
	probeSessID := ""
	for _, sess := range sessions {
		if sess.AgentID == targetAgentID && !sess.Archived {
			probeSessID = sess.ID
			break
		}
	}
	if probeSessID == "" {
		for _, sess := range sessions {
			if sess.AgentID == targetAgentID {
				probeSessID = sess.ID
				break
			}
		}
	}
	if probeSessID == "" && canProbe {
		probeSessID = "__probe__"
	}
	if probeSessID == "" {
		s.handoff.models = nil
		s.handoff.groupedModels = nil
		s.handoff.loadingModels = false
		s.handoff.modelError = "目标 Agent 尚无会话，无法读取可用模型。"
		s.handoff.syncEpoch++
		s.handoff.mu.Unlock()
		s.requestModalRepaint()
		return
	}
	s.handoff.modelSeq++
	seq := s.handoff.modelSeq
	s.handoff.loadingModels = true
	s.handoff.modelError = ""
	s.handoff.models = nil
	s.handoff.groupedModels = nil
	s.handoff.modelKey = ""
	s.handoff.effort = ""
	s.handoff.syncEpoch++
	s.handoff.mu.Unlock()
	s.requestModalRepaint()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		items, err := s.client.ListSessionModels(ctx, probeSessID, targetAgentID)
		s.handoff.mu.Lock()
		if seq != s.handoff.modelSeq {
			s.handoff.mu.Unlock()
			return
		}
		s.handoff.loadingModels = false
		if err != nil {
			s.handoff.modelError = "读取可用模型失败：" + err.Error()
			s.handoff.mu.Unlock()
			s.requestModalRepaint()
			return
		}
		s.handoff.models = items
		groups := state.GroupModelsWithOptions(items, nil, state.GroupModelsOptions{
			TreatAllAsAntigravity: isAgy,
		})
		s.handoff.groupedModels = groups

		// Auto-preselect matching source model & effort (or first available group for quick handoff).
		var matched *state.ModelGroup
		srcModel := strings.TrimSpace(src.SelectedModel)
		if targetAgentID == src.AgentID && srcModel != "" {
			for i := range groups {
				g := &groups[i]
				if g.Key == srcModel || g.BaseModel == srcModel || g.DefaultVariant.Model == srcModel {
					matched = g
					break
				}
				for _, v := range g.Variants {
					if v.ModelID == srcModel || v.Choice.Model == srcModel {
						matched = g
						break
					}
				}
				if matched != nil {
					break
				}
			}
		}
		if matched == nil && len(groups) > 0 {
			matched = &groups[0]
		}
		if matched != nil {
			s.handoff.modelKey = matched.Key
			if isAgy {
				if matched.IsGrouped && len(matched.Variants) > 1 {
					_, parsedEff := state.ParseAntigravityModelID(srcModel)
					chosenEff := matched.Variants[0].Effort
					for _, v := range matched.Variants {
						if v.Choice.Model == srcModel || (parsedEff != "" && v.Effort == parsedEff) {
							chosenEff = v.Effort
							break
						}
					}
					if chosenEff == "" {
						_, _, defEff := state.ResolveModelID(*matched, "")
						chosenEff = defEff
					}
					s.handoff.effort = chosenEff
				} else {
					s.handoff.effort = ""
				}
			} else {
				eff := state.NormalizeEffort(src.SelectedReasoningEffort)
				if eff == "" {
					eff = "medium"
				}
				s.handoff.effort = eff
			}
		}
		s.handoff.syncEpoch++
		s.handoff.mu.Unlock()
		s.requestModalRepaint()
	}()
}

func (s *Sidebar) submitHandoff() {
	s.handoff.mu.Lock()
	if s.handoff.submitting {
		s.handoff.mu.Unlock()
		return
	}
	src := s.handoff.source
	targetID := s.handoff.agentID
	var targetAg api.Agent
	foundTarget := false
	for _, ag := range s.handoff.targets {
		if ag.ID == targetID {
			targetAg = ag
			foundTarget = true
			break
		}
	}
	var selGroup *state.ModelGroup
	for i := range s.handoff.groupedModels {
		if s.handoff.groupedModels[i].Key == s.handoff.modelKey {
			cp := s.handoff.groupedModels[i]
			selGroup = &cp
			break
		}
	}
	isAgy := canonicalAgentKind(targetAg.Kind) == "antigravity"
	showEffort := !isAgy || (selGroup != nil && selGroup.IsGrouped && len(selGroup.Variants) > 1)
	effort := s.handoff.effort
	archiveSrc := s.handoff.archiveSource
	migrateSched := s.handoff.migrateSchedules && len(s.handoff.sourceSchedules) > 0
	if !foundTarget || selGroup == nil || (showEffort && effort == "") {
		s.handoff.mu.Unlock()
		return
	}
	provider, modelID, _ := state.ResolveModelID(*selGroup, effort)
	wireEffort := effort
	if isAgy {
		wireEffort = ""
	}
	opID := randomOperationID("handoff")
	s.handoff.submitting = true
	s.handoff.operationID = opID
	s.handoff.submitError = ""
	s.handoff.mu.Unlock()
	s.requestModalRepaint()

	if s.client == nil {
		s.handoff.mu.Lock()
		s.handoff.submitting = false
		s.handoff.submitError = "未连接到后端服务"
		s.handoff.mu.Unlock()
		s.requestModalRepaint()
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		created, err := s.client.HandoffSessionWithOptions(ctx, src.ID, api.HandoffSessionRequest{
			OperationID:      opID,
			SourceAgentID:    src.AgentID,
			TargetAgentID:    targetAg.ID,
			Provider:         provider,
			Model:            modelID,
			Effort:           wireEffort,
			ArchiveSource:    archiveSrc,
			MigrateSchedules: migrateSched,
		})
		if err != nil {
			s.handoff.mu.Lock()
			s.handoff.submitting = false
			s.handoff.operationID = ""
			s.handoff.submitError = err.Error()
			s.handoff.mu.Unlock()
			s.store.PushToast("会话转交失败："+err.Error(), state.ToastError, 4*time.Second)
			s.requestModalRepaint()
			return
		}
		if archiveSrc {
			s.store.Update(func(st *state.State) {
				key := src.Key()
				if cur, ok := st.Sessions[key]; ok {
					cur.Archived = true
					cur.ArchivedAt = time.Now().UTC().Format(time.RFC3339)
					st.Sessions[key] = cur
				}
			})
		}
		s.handoff.mu.Lock()
		s.handoff.submitting = false
		s.handoff.operationID = ""
		s.handoff.open = false
		s.handoff.mu.Unlock()

		s.selectCreatedSession(created.Session)
		msg := fmt.Sprintf("已转交给 %s", formatNewSessionAgentLabel(targetAg))
		if created.MigratedSchedulesCount > 0 {
			msg = fmt.Sprintf("已转交给 %s（同步交接 %d 个定时任务）", formatNewSessionAgentLabel(targetAg), created.MigratedSchedulesCount)
		}
		s.store.PushToast(msg, state.ToastSuccess, 3500*time.Millisecond)
		s.requestModalRepaint()
	}()
}

func (s *Sidebar) cancelInFlightHandoff() {
	s.handoff.mu.Lock()
	opID := s.handoff.operationID
	s.handoff.mu.Unlock()
	if opID == "" || s.client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_, _ = s.client.CancelHandoff(ctx, opID)
	}()
}

func (s *Sidebar) renderHandoffModal() {
	isOpen := func() bool {
		s.handoff.mu.Lock()
		defer s.handoff.mu.Unlock()
		return s.handoff.open
	}
	canDismiss := func() bool {
		s.handoff.mu.Lock()
		defer s.handoff.mu.Unlock()
		return !s.handoff.submitting
	}
	onDismiss := func() {
		s.handoff.mu.Lock()
		if !s.handoff.submitting {
			s.handoff.open = false
		}
		s.handoff.mu.Unlock()
	}

	renderBraunDialog(s.modalRev(), isOpen, canDismiss, onDismiss, func(backdrop, panel ui.Element) {
		agentSig := syncTextSignal(s.modalRev(), func() (string, uint64) {
			s.handoff.mu.Lock()
			defer s.handoff.mu.Unlock()
			return s.handoff.agentID, s.handoff.syncEpoch
		})
		modelSig := syncTextSignal(s.modalRev(), func() (string, uint64) {
			s.handoff.mu.Lock()
			defer s.handoff.mu.Unlock()
			return s.handoff.modelKey, s.handoff.syncEpoch
		})
		isSubmitting := ui.NewMemo(func() bool {
			s.modalRev().Track()
			s.handoff.mu.Lock()
			defer s.handoff.mu.Unlock()
			return s.handoff.submitting
		})
		hasTargets := ui.NewMemo(func() bool {
			s.modalRev().Track()
			s.handoff.mu.Lock()
			defer s.handoff.mu.Unlock()
			return len(s.handoff.targets) > 0
		})
		modelSelectDisabled := ui.NewMemo(func() bool {
			s.modalRev().Track()
			s.handoff.mu.Lock()
			defer s.handoff.mu.Unlock()
			return s.handoff.submitting || s.handoff.agentID == "" || s.handoff.loadingModels || len(s.handoff.groupedModels) == 0
		})

		backdrop.Style(style.Background(func() style.Color {
			return s.modalPalette().OverlayBackdrop
		}))
		panel.Key("handoff-dialog").
			Label("交接会话").
			Style(
				style.Width(440),
				style.Padding(18),
				style.Gap(12),
				style.Radius(12),
				style.BorderWidth(1),
				style.Dynamic(func() style.Attr {
					p := s.modalPalette()
					return style.Of(
						style.Background(p.CardBg),
						style.BorderColor(p.BorderStrong),
						style.Shadow(modalPanelShadow(p.Dark)),
					)
				}),
			)

		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
			ui.Text("交接会话").Style(
				style.FontSize(14.5),
				style.FontWeight(650),
				style.TextColor(func() style.Color { return s.modalPalette().Ink }),
			)
			ui.ButtonBase().Key("handoff-close").
				Style(
					style.Width(26),
					style.Height(26),
					style.Radius(6),
					style.Align(style.Center),
					style.Justify(style.Center),
					style.Cursor(style.CursorPointer),
					style.Hover(style.Background(theme.ColorCardHover)),
				).
				Label("关闭交接弹窗").
				Disabled(isSubmitting).
				OnClick(func() {
					s.handoff.mu.Lock()
					if !s.handoff.submitting {
						s.handoff.open = false
					}
					s.handoff.mu.Unlock()
					s.bumpModal()
				}).
				Children(func() {
					if ic := theme.Icon("x"); ic != nil {
						ui.Icon(ic).Style(
							style.FontSize(14),
							style.TextColor(func() style.Color { return s.modalPalette().Muted }),
						)
					}
				})
		})

		ui.Text(func() string {
			s.modalRev().Track()
			s.handoff.mu.Lock()
			src := s.handoff.source
			s.handoff.mu.Unlock()
			return "源会话：" + displaySessionTitle(src)
		}).Style(
			style.FontSize(11.5),
			style.TextColor(func() style.Color { return s.modalPalette().Muted }),
			style.SingleLine(true),
			style.Ellipsis("…"),
		)

		// 1. Target Agent picker
		ui.Column().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
			ui.Text("目标 Agent").Style(
				style.FontSize(12),
				style.FontWeight(600),
				style.TextColor(func() style.Color { return s.modalPalette().Ink }),
			)
			ui.Show(hasTargets, func() {
				sel := ui.SelectBase(agentSig)
				sel.Trigger.Key("handoff-agent-sel").
					Style(
						style.Width(style.Fill),
						style.Height(32),
						style.Padding(0, 10),
						style.Gap(7),
						style.Radius(8),
						style.Background(func() style.Color { return s.modalPalette().WellBg }),
						style.BorderWidth(1),
						style.BorderColor(func() style.Color { return s.modalPalette().Border }),
						style.Align(style.Center),
						style.Justify(style.SpaceBetween),
						style.Cursor(style.CursorPointer),
					).
					Label("目标 Agent").
					Disabled(isSubmitting).
					OnChange(func() {
						agVal := agentSig.Peek()
						s.handoff.mu.Lock()
						changed := agVal != s.handoff.agentID
						if changed {
							s.handoff.agentID = agVal
						}
						s.handoff.mu.Unlock()
						if changed {
							var allSessions []api.Session
							s.store.Read(func(st *state.State) {
								for _, item := range st.Sessions {
									allSessions = append(allSessions, item)
								}
							})
							s.loadHandoffModels(agVal, allSessions)
							s.bumpModal()
						}
					}).
					Children(func() {
						ui.Dynamic(func() {
							s.modalRev().Track()
							p := s.modalPalette()
							curID := agentSig.Get()
							s.handoff.mu.Lock()
							src := s.handoff.source
							var selTarget *api.Agent
							for i := range s.handoff.targets {
								if s.handoff.targets[i].ID == curID {
									cp := s.handoff.targets[i]
									selTarget = &cp
									break
								}
							}
							s.handoff.mu.Unlock()

							curLbl := "请选择 Agent"
							if selTarget != nil {
								curLbl = formatNewSessionAgentLabel(*selTarget)
								if selTarget.ID == src.AgentID {
									curLbl += "（当前 · 新开会话）"
								}
								if bmp := theme.AgentBrandBitmap(selTarget.Kind, p.Dark); bmp != nil {
									ui.Image(bmp).Fit(ui.Contain).Style(style.Width(15), style.Height(15), style.NoShrink(true))
								}
							}
							ui.Text(curLbl).Style(style.FontSize(12), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
							if ic := theme.Icon("chevron-down"); ic != nil {
								ui.Icon(ic).Style(style.FontSize(12), style.TextColor(p.Muted), style.NoShrink(true))
							}
						})
					})
				sel.Popup(func(pop ui.Element) {
					pop.Style(
						style.Padding(4),
						style.Radius(9),
						style.Background(func() style.Color { return s.modalPalette().CardBg }),
						style.BorderWidth(1),
						style.BorderColor(func() style.Color { return s.modalPalette().BorderStrong }),
						style.MaxHeight(220),
						style.Overflow(style.Scroll),
					)
					s.handoff.mu.Lock()
					targets := append([]api.Agent(nil), s.handoff.targets...)
					src := s.handoff.source
					s.handoff.mu.Unlock()
					for _, ag := range targets {
						agCopy := ag
						lbl := formatNewSessionAgentLabel(agCopy)
						if agCopy.ID == src.AgentID {
							lbl += "（当前 · 新开会话）"
						}
						sel.Item(agCopy.ID).
							Label(lbl).
							Style(
								style.Padding(6, 9),
								style.Radius(6),
								style.Gap(7),
								style.Align(style.Center),
								style.Cursor(style.CursorPointer),
								style.Hover(style.Background(theme.ColorCardHover)),
								style.Focused(style.Background(theme.ColorCardHover)),
							).
							Children(func() {
								ui.Dynamic(func() {
									p := s.modalPalette()
									if bmp := theme.AgentBrandBitmap(agCopy.Kind, p.Dark); bmp != nil {
										ui.Image(bmp).Fit(ui.Contain).Style(style.Width(14), style.Height(14), style.NoShrink(true))
									}
								})
								ui.Text(lbl).Style(
									style.FontSize(12),
									style.TextColor(func() style.Color { return s.modalPalette().Ink }),
									style.SingleLine(true),
									style.Grow(1),
								)
							})
					}
				})
			}, func() {
				ui.Text("同一环境暂无可用的目标 Agent").Style(
					style.FontSize(12),
					style.TextColor(func() style.Color { return s.modalPalette().Red }),
				)
			})
		})

		// 2. Model picker
		ui.Column().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
			ui.Text("模型").Style(
				style.FontSize(12),
				style.FontWeight(600),
				style.TextColor(func() style.Color { return s.modalPalette().Ink }),
			)
			sel := ui.SelectBase(modelSig)
			sel.Trigger.Key("handoff-model-sel").
				Style(
					style.Width(style.Fill),
					style.Height(32),
					style.Padding(0, 10),
					style.Gap(6),
					style.Radius(8),
					style.Background(func() style.Color { return s.modalPalette().WellBg }),
					style.BorderWidth(1),
					style.BorderColor(func() style.Color { return s.modalPalette().Border }),
					style.Align(style.Center),
					style.Justify(style.SpaceBetween),
					style.Cursor(style.CursorPointer),
				).
				Label("交接模型").
				Disabled(modelSelectDisabled).
				OnChange(func() {
					mVal := modelSig.Peek()
					s.handoff.mu.Lock()
					s.handoff.modelKey = mVal
					var targetAg api.Agent
					for _, ag := range s.handoff.targets {
						if ag.ID == s.handoff.agentID {
							targetAg = ag
							break
						}
					}
					if canonicalAgentKind(targetAg.Kind) == "antigravity" {
						var nextGrp *state.ModelGroup
						for i := range s.handoff.groupedModels {
							if s.handoff.groupedModels[i].Key == mVal {
								nextGrp = &s.handoff.groupedModels[i]
								break
							}
						}
						if nextGrp != nil && nextGrp.IsGrouped && len(nextGrp.Variants) > 1 {
							_, _, resolvedEff := state.ResolveModelID(*nextGrp, s.handoff.effort)
							if resolvedEff == "" {
								resolvedEff = nextGrp.Variants[0].Effort
							}
							s.handoff.effort = resolvedEff
						} else {
							s.handoff.effort = ""
						}
					}
					s.handoff.mu.Unlock()
					s.bumpModal()
				}).
				Children(func() {
					ui.Text(func() string {
						s.modalRev().Track()
						mKey := modelSig.Get()
						s.handoff.mu.Lock()
						loading := s.handoff.loadingModels
						var baseName string
						for i := range s.handoff.groupedModels {
							if s.handoff.groupedModels[i].Key == mKey {
								baseName = s.handoff.groupedModels[i].BaseName
								break
							}
						}
						s.handoff.mu.Unlock()
						if loading {
							return "正在读取模型…"
						}
						if baseName != "" {
							return baseName
						}
						return "请选择模型"
					}).Style(
						style.FontSize(12),
						style.TextColor(func() style.Color { return s.modalPalette().Ink }),
						style.SingleLine(true),
						style.Ellipsis("…"),
						style.Grow(1),
						style.MinWidth(0),
					)
					if ic := theme.Icon("chevron-down"); ic != nil {
						ui.Icon(ic).Style(
							style.FontSize(12),
							style.TextColor(func() style.Color { return s.modalPalette().Muted }),
							style.NoShrink(true),
						)
					}
				})
			sel.Popup(func(pop ui.Element) {
				pop.Style(
					style.Padding(4),
					style.Radius(9),
					style.Background(func() style.Color { return s.modalPalette().CardBg }),
					style.BorderWidth(1),
					style.BorderColor(func() style.Color { return s.modalPalette().BorderStrong }),
					style.MaxHeight(220),
					style.Overflow(style.Scroll),
				)
				s.handoff.mu.Lock()
				groupedModels := append([]state.ModelGroup(nil), s.handoff.groupedModels...)
				s.handoff.mu.Unlock()
				for _, g := range groupedModels {
					grp := g
					sel.Item(grp.Key).
						Label(grp.BaseName).
						Style(
							style.Padding(6, 9),
							style.Radius(6),
							style.Gap(6),
							style.Align(style.Center),
							style.Cursor(style.CursorPointer),
							style.Hover(style.Background(theme.ColorCardHover)),
							style.Focused(style.Background(theme.ColorCardHover)),
						).
						Children(func() {
							ui.Text(grp.BaseName).Style(
								style.FontSize(12),
								style.TextColor(func() style.Color { return s.modalPalette().Ink }),
								style.SingleLine(true),
								style.Grow(1),
							)
							if grp.Provider != "" {
								ui.Text(grp.Provider).Style(
									style.FontSize(10.5),
									style.TextColor(func() style.Color { return s.modalPalette().Subtle }),
									style.SingleLine(true),
								)
							}
						})
				}
			})

			ui.Dynamic(func() {
				s.modalRev().Track()
				p := s.modalPalette()
				s.handoff.mu.Lock()
				modelErr := s.handoff.modelError
				s.handoff.mu.Unlock()
				if modelErr != "" {
					ui.Text(modelErr).Style(style.FontSize(11.5), style.TextColor(p.Red))
				}
			})
		})

		// 3. Effort pills, schedule & archive checkboxes, errors, and footer
		ui.Dynamic(func() {
			s.modalRev().Track()
			p := s.modalPalette()

			s.handoff.mu.Lock()
			targets := append([]api.Agent(nil), s.handoff.targets...)
			agentID := s.handoff.agentID
			groupedModels := append([]state.ModelGroup(nil), s.handoff.groupedModels...)
			modelKey := s.handoff.modelKey
			effort := s.handoff.effort
			archiveSrc := s.handoff.archiveSource
			srcScheds := append([]api.SessionSchedule(nil), s.handoff.sourceSchedules...)
			schedLoaded := s.handoff.schedulesLoaded
			migrateSched := s.handoff.migrateSchedules
			submitting := s.handoff.submitting
			submitErr := s.handoff.submitError
			s.handoff.mu.Unlock()

			var selTarget *api.Agent
			for i := range targets {
				if targets[i].ID == agentID {
					selTarget = &targets[i]
					break
				}
			}
			isAgy := selTarget != nil && canonicalAgentKind(selTarget.Kind) == "antigravity"
			var selGroup *state.ModelGroup
			for i := range groupedModels {
				if groupedModels[i].Key == modelKey {
					selGroup = &groupedModels[i]
					break
				}
			}
			agyNeedsEffort := isAgy && selGroup != nil && selGroup.IsGrouped && len(selGroup.Variants) > 1
			showEffort := !isAgy || agyNeedsEffort
			effortOpts := state.CanonicalEfforts
			if agyNeedsEffort {
				effortOpts = make([]state.EffortOption, 0, len(selGroup.Variants))
				for _, v := range selGroup.Variants {
					effortOpts = append(effortOpts, state.EffortOption{Value: v.Effort, Label: v.Label})
				}
			}

			// 3. Reasoning effort segmented pills
			if showEffort && len(effortOpts) > 0 {
				ui.Column().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
					ui.Text("思考程度").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(p.Ink))
					ui.Row().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
						for _, opt := range effortOpts {
							optVal := opt.Value
							optLbl := opt.Label
							active := effort == optVal
							attrs := []style.Attr{
								style.Grow(1),
								style.Height(28),
								style.Radius(7),
								style.Align(style.Center),
								style.Justify(style.Center),
								style.Cursor(style.CursorPointer),
							}
							if active {
								attrs = append(attrs, style.Background(p.OrangeSoft), style.BorderWidth(1.5), style.BorderColor(p.Orange))
							} else {
								attrs = append(attrs, style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.Border))
								if !submitting {
									attrs = append(attrs, style.Hover(style.Background(p.CardHover), style.BorderColor(p.BorderStrong)))
								}
							}
							btn := ui.ButtonBase().Key("handoff-eff-" + optVal).
								Style(attrs...).
								Label("思考程度：" + optLbl).
								Disabled(submitting).
								OnClick(func() {
									if submitting {
										return
									}
									s.handoff.mu.Lock()
									s.handoff.effort = optVal
									s.handoff.mu.Unlock()
									s.bumpModal()
								})
							btn.Children(func() {
								fg := p.Muted
								if active {
									fg = p.Orange
								}
								ui.Text(optLbl).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(fg), style.SingleLine(true))
							})
						}
					})
				})
			}

			// 4. Schedule migration & archive source checkboxes
			schedLabel := "正在检查原会话的定时任务…"
			if schedLoaded {
				if len(srcScheds) > 0 {
					var names []string
					for i := 0; i < len(srcScheds) && i < 2; i++ {
						names = append(names, srcScheds[i].Name)
					}
					suffix := strings.Join(names, "、")
					if len(srcScheds) > 2 {
						suffix += " 等"
					}
					schedLabel = fmt.Sprintf("同时将原会话的 %d 个定时任务交接给新会话（%s）", len(srcScheds), suffix)
				} else {
					schedLabel = "同时交接原会话的定时任务（当前会话暂无定时任务）"
				}
			}
			renderModalCheckboxRow(
				p, "handoff-migrate-sched",
				len(srcScheds) > 0 && migrateSched,
				submitting || (schedLoaded && len(srcScheds) == 0),
				false,
				schedLabel,
				func(next bool) {
					s.handoff.mu.Lock()
					s.handoff.migrateSchedules = next
					s.handoff.mu.Unlock()
					s.bumpModal()
				},
			)

			renderModalCheckboxRow(
				p, "handoff-archive-src",
				archiveSrc,
				submitting,
				false,
				"交接完成后自动归档原会话并释放内存（保留历史与 Token 统计）",
				func(next bool) {
					s.handoff.mu.Lock()
					s.handoff.archiveSource = next
					s.handoff.mu.Unlock()
					s.bumpModal()
				},
			)

			if archiveSrc && len(srcScheds) > 0 && !migrateSched {
				ui.Text("提示：未勾选定时任务交接时，原会话归档后其定时任务会自动暂停且不再执行。").
					Style(style.FontSize(11), style.TextColor(p.Muted))
			}
			if submitErr != "" {
				ui.Text(submitErr).Style(style.FontSize(11.5), style.TextColor(p.Red))
			}

			// Footer
			ui.Row().Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(8), style.Margin(4, 0, 0, 0)).Children(func() {
				if submitting {
					ui.ButtonBase().Key("handoff-abort").
						Style(
							style.Height(30),
							style.Padding(0, 12),
							style.Radius(7),
							style.Background(p.RedSoft),
							style.BorderWidth(1),
							style.BorderColor(p.Red.Alpha(0.4)),
							style.Align(style.Center),
							style.Cursor(style.CursorPointer),
						).
						Label("取消交接").
						OnClick(func() {
							s.cancelInFlightHandoff()
						}).
						Children(func() {
							ui.Text("取消交接").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(p.Red))
						})
				} else {
					ui.ButtonBase().Key("handoff-cancel").
						Style(
							style.Height(30),
							style.Padding(0, 12),
							style.Radius(7),
							style.Background(p.CardBg),
							style.BorderWidth(1),
							style.BorderColor(p.Border),
							style.Align(style.Center),
							style.Cursor(style.CursorPointer),
							style.Hover(style.Background(p.CardHover)),
						).
						Label("取消").
						OnClick(func() {
							s.handoff.mu.Lock()
							if !s.handoff.submitting {
								s.handoff.open = false
							}
							s.handoff.mu.Unlock()
							s.bumpModal()
						}).
						Children(func() {
							ui.Text("取消").Style(style.FontSize(12), style.TextColor(p.Ink))
						})
				}

				canSubmit := !submitting && agentID != "" && modelKey != "" && (!showEffort || effort != "")
				btnText := "交接"
				if submitting {
					btnText = "交接中…"
				}
				ui.ButtonBase().Key("handoff-submit").
					Style(
						style.Height(30),
						style.Padding(0, 14),
						style.Radius(7),
						style.Background(p.Orange),
						style.Align(style.Center),
						style.Cursor(style.CursorPointer),
						style.Disabled(style.Opacity(0.5)),
					).
					Label("确认交接").
					Disabled(!canSubmit).
					OnClick(func() {
						if canSubmit {
							s.submitHandoff()
						}
					}).
					Children(func() {
						ui.Text(btnText).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(p.SubmitInk))
					})
			})
		})
	})
}

// =========================================================================
// 3. MoveSessionModal (1:1 SessionRail.tsx:645-736 & 2201-2283)
// =========================================================================

type moveCandidateProject struct {
	Workspace  string
	Label      string
	ProjectKey string
}

type moveSessModalState struct {
	mu sync.Mutex

	open          bool
	epoch         int
	syncEpoch     uint64
	target        api.Session
	candidates    []moveCandidateProject
	workspace     string
	useCustomPath bool
	submitting    bool
	submitError   string
}

func (s *Sidebar) OpenMoveSessionModal(sess api.Session) {
	now := time.Now()
	snap := captureSidebarSnapshot(s.store, now)

	targetConn := strings.TrimSpace(sess.ConnectionID)
	if targetConn == "" {
		if ag, ok := snap.Agents[sess.AgentID]; ok {
			targetConn = strings.TrimSpace(ag.ConnectionID)
		}
	}
	targetNormConn := normalizeAgentEnv(targetConn)
	curNormWS := normalizeWorkspacePath(sess.Workspace)

	seen := make(map[string]bool)
	var candidates []moveCandidateProject
	addCand := func(ws, label, conn, projKey string) {
		ws = strings.TrimSpace(ws)
		if ws == "" {
			return
		}
		if normalizeAgentEnv(conn) != targetNormConn {
			return
		}
		norm := normalizeWorkspacePath(ws)
		if norm == "" || norm == curNormWS || seen[norm] {
			return
		}
		seen[norm] = true
		disp := strings.TrimSpace(label)
		if disp == "" {
			disp = workspaceBasename(ws)
		}
		fullLbl := disp
		if disp != ws {
			fullLbl = fmt.Sprintf("%s (%s)", disp, ws)
		}
		candidates = append(candidates, moveCandidateProject{
			Workspace:  ws,
			Label:      fullLbl,
			ProjectKey: projKey,
		})
	}

	s.store.Read(func(st *state.State) {
		for _, pr := range st.Projects {
			if pr.ProjectID == "__no_project__" {
				continue
			}
			conn := pr.ConnectionID
			if conn == "" && pr.AgentID != "" {
				conn = snap.Agents[pr.AgentID].ConnectionID
			}
			addCand(pr.Workspace, pr.ProjectName, conn, "")
		}
	})
	for i := range snap.Projects {
		g := &snap.Projects[i]
		conn := effectiveProjectConnectionID(g, snap.Agents)
		addCand(g.Workspace, g.Label, conn, g.Key)
	}
	sort.Slice(candidates, func(i, j int) bool {
		return strings.ToLower(candidates[i].Label) < strings.ToLower(candidates[j].Label)
	})

	s.moveSess.mu.Lock()
	s.moveSess.open = true
	s.moveSess.epoch++
	s.moveSess.syncEpoch++
	s.moveSess.target = sess
	s.moveSess.candidates = candidates
	s.moveSess.workspace = ""
	s.moveSess.useCustomPath = len(candidates) == 0
	s.moveSess.submitting = false
	s.moveSess.submitError = ""
	s.moveSess.mu.Unlock()
	s.requestModalRepaint()
}

func (s *Sidebar) MoveSessionModalOpen() bool {
	s.moveSess.mu.Lock()
	defer s.moveSess.mu.Unlock()
	return s.moveSess.open
}

func (s *Sidebar) submitMoveSession() {
	s.moveSess.mu.Lock()
	if s.moveSess.submitting {
		s.moveSess.mu.Unlock()
		return
	}
	target := s.moveSess.target
	nextWS := strings.TrimSpace(s.moveSess.workspace)
	if nextWS == "" || normalizeWorkspacePath(nextWS) == normalizeWorkspacePath(target.Workspace) {
		s.moveSess.mu.Unlock()
		return
	}
	var matchedProjKey string
	for _, item := range s.moveSess.candidates {
		if normalizeWorkspacePath(item.Workspace) == normalizeWorkspacePath(nextWS) {
			matchedProjKey = item.ProjectKey
			break
		}
	}
	s.moveSess.submitting = true
	s.moveSess.submitError = ""
	s.moveSess.mu.Unlock()
	s.requestModalRepaint()

	if s.client == nil {
		s.moveSess.mu.Lock()
		s.moveSess.submitting = false
		s.moveSess.submitError = "未连接到后端服务"
		s.moveSess.mu.Unlock()
		s.requestModalRepaint()
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		updated, err := s.client.UpdateSession(ctx, target.ID, api.UpdateSessionRequest{
			AgentID:   target.AgentID,
			Workspace: &nextWS,
		})
		if err != nil {
			s.moveSess.mu.Lock()
			s.moveSess.submitting = false
			s.moveSess.submitError = err.Error()
			s.moveSess.mu.Unlock()
			s.store.PushToast("移动会话项目失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
			s.requestModalRepaint()
			return
		}
		if updated.ID == "" {
			updated = target
			updated.Workspace = nextWS
		}
		s.store.UpsertSession(updated)
		if matchedProjKey != "" {
			s.store.SetProjectCollapsed(matchedProjKey, false)
		}
		s.moveSess.mu.Lock()
		s.moveSess.submitting = false
		s.moveSess.open = false
		s.moveSess.mu.Unlock()
		targetName := updated.ProjectName
		if targetName == "" {
			targetName = workspaceBasename(nextWS)
		}
		s.store.PushToast(fmt.Sprintf("已将「%s」移动到 %s", displaySessionTitle(updated), targetName), state.ToastSuccess, 3*time.Second)
		s.requestModalRepaint()
	}()
}

func (s *Sidebar) renderMoveSessionModal() {
	isOpen := func() bool {
		s.moveSess.mu.Lock()
		defer s.moveSess.mu.Unlock()
		return s.moveSess.open
	}
	canDismiss := func() bool {
		s.moveSess.mu.Lock()
		defer s.moveSess.mu.Unlock()
		return !s.moveSess.submitting
	}
	onDismiss := func() {
		s.moveSess.mu.Lock()
		if !s.moveSess.submitting {
			s.moveSess.open = false
		}
		s.moveSess.mu.Unlock()
	}

	renderBraunDialog(s.modalRev(), isOpen, canDismiss, onDismiss, func(backdrop, panel ui.Element) {
		wsSig := syncTextSignal(s.modalRev(), func() (string, uint64) {
			s.moveSess.mu.Lock()
			defer s.moveSess.mu.Unlock()
			return s.moveSess.workspace, s.moveSess.syncEpoch
		})
		isSubmitting := ui.NewMemo(func() bool {
			s.modalRev().Track()
			s.moveSess.mu.Lock()
			defer s.moveSess.mu.Unlock()
			return s.moveSess.submitting
		})
		showSelect := ui.NewMemo(func() bool {
			s.modalRev().Track()
			s.moveSess.mu.Lock()
			defer s.moveSess.mu.Unlock()
			return len(s.moveSess.candidates) > 0 && !s.moveSess.useCustomPath
		})
		canSubmit := ui.NewMemo(func() bool {
			s.modalRev().Track()
			ws := strings.TrimSpace(wsSig.Get())
			s.moveSess.mu.Lock()
			sub := s.moveSess.submitting
			targetWS := s.moveSess.target.Workspace
			s.moveSess.mu.Unlock()
			return !sub && ws != "" && normalizeWorkspacePath(ws) != normalizeWorkspacePath(targetWS)
		})

		backdrop.Style(style.Background(func() style.Color {
			return s.modalPalette().OverlayBackdrop
		}))
		panel.Key("move-sess-dialog").
			Label("移动会话到其他项目").
			Style(
				style.Width(430),
				style.Padding(18),
				style.Gap(11),
				style.Radius(12),
				style.BorderWidth(1),
				style.Dynamic(func() style.Attr {
					p := s.modalPalette()
					return style.Of(
						style.Background(p.CardBg),
						style.BorderColor(p.BorderStrong),
						style.Shadow(modalPanelShadow(p.Dark)),
					)
				}),
			)

		ui.Text("移动会话到其他项目").Style(
			style.FontSize(14.5),
			style.FontWeight(650),
			style.TextColor(func() style.Color { return s.modalPalette().Ink }),
		)

		ui.Dynamic(func() {
			s.modalRev().Track()
			p := s.modalPalette()
			s.moveSess.mu.Lock()
			target := s.moveSess.target
			s.moveSess.mu.Unlock()

			ui.Text("会话："+displaySessionTitle(target)).Style(style.FontSize(11.5), style.TextColor(p.Muted), style.SingleLine(true), style.Ellipsis("…"))
			if target.Workspace != "" {
				ui.Text("当前项目："+target.Workspace).Style(style.FontSize(11), style.Font("monospace"), style.TextColor(p.Subtle))
			}
		})

		ui.Show(showSelect, func() {
			sel := ui.SelectBase(wsSig)
			sel.Trigger.Key("move-sess-sel").
				Style(
					style.Width(style.Fill),
					style.Height(32),
					style.Padding(0, 10),
					style.Radius(8),
					style.Background(func() style.Color { return s.modalPalette().WellBg }),
					style.BorderWidth(1),
					style.BorderColor(func() style.Color { return s.modalPalette().Border }),
					style.Align(style.Center),
					style.Justify(style.SpaceBetween),
					style.Cursor(style.CursorPointer),
				).
				Label("选择目标项目").
				Disabled(isSubmitting).
				OnChange(func() {
					val := wsSig.Peek()
					s.moveSess.mu.Lock()
					s.moveSess.workspace = val
					s.moveSess.mu.Unlock()
				}).
				Children(func() {
					ui.Text(func() string {
						s.modalRev().Track()
						cur := wsSig.Get()
						s.moveSess.mu.Lock()
						defer s.moveSess.mu.Unlock()
						for _, item := range s.moveSess.candidates {
							if item.Workspace == cur {
								return item.Label
							}
						}
						return "选择要移入的目标项目"
					}).Style(
						style.FontSize(12),
						style.TextColor(func() style.Color { return s.modalPalette().Ink }),
						style.SingleLine(true),
						style.Ellipsis("…"),
						style.Grow(1),
						style.MinWidth(0),
					)
					if ic := theme.Icon("chevron-down"); ic != nil {
						ui.Icon(ic).Style(
							style.FontSize(12),
							style.TextColor(func() style.Color { return s.modalPalette().Muted }),
							style.NoShrink(true),
						)
					}
				})
			sel.Popup(func(pop ui.Element) {
				pop.Style(
					style.Padding(4),
					style.Radius(9),
					style.Background(func() style.Color { return s.modalPalette().CardBg }),
					style.BorderWidth(1),
					style.BorderColor(func() style.Color { return s.modalPalette().BorderStrong }),
					style.MaxHeight(220),
					style.Overflow(style.Scroll),
				)
				s.moveSess.mu.Lock()
				candidates := append([]moveCandidateProject(nil), s.moveSess.candidates...)
				s.moveSess.mu.Unlock()
				for _, item := range candidates {
					it := item
					sel.Item(it.Workspace).
						Label(it.Label).
						Style(
							style.Padding(6, 9),
							style.Radius(6),
							style.Cursor(style.CursorPointer),
							style.Hover(style.Background(theme.ColorCardHover)),
							style.Focused(style.Background(theme.ColorCardHover)),
						).
						Children(func() {
							ui.Text(it.Label).Style(
								style.FontSize(12),
								style.TextColor(func() style.Color { return s.modalPalette().Ink }),
								style.SingleLine(true),
								style.Ellipsis("…"),
							)
						})
				}
			})
		}, func() {
			s.moveSess.mu.Lock()
			epoch := s.moveSess.epoch
			s.moveSess.mu.Unlock()
			ui.TextInput(wsSig).
				Placeholder("输入目标项目绝对路径").
				OnChange(func() {
					val := wsSig.Peek()
					s.moveSess.mu.Lock()
					s.moveSess.workspace = val
					s.moveSess.mu.Unlock()
				}).
				OnSubmit(func() {
					s.submitMoveSession()
				}).
				Key(fmt.Sprintf("move-sess-ws-%d", epoch)).
				Style(style.Width(style.Fill)).
				AutoFocus().
				Label("目标项目路径").
				Disabled(isSubmitting)
		})

		ui.Dynamic(func() {
			s.modalRev().Track()
			p := s.modalPalette()
			s.moveSess.mu.Lock()
			hasCandidates := len(s.moveSess.candidates) > 0
			customPath := s.moveSess.useCustomPath
			submitting := s.moveSess.submitting
			submitErr := s.moveSess.submitError
			s.moveSess.mu.Unlock()

			if hasCandidates {
				toggleLbl := "手动输入其他目录路径"
				if customPath {
					toggleLbl = "从已有项目中选择"
				}
				attrs := []style.Attr{
					style.Height(24),
					style.Padding(0, 8),
					style.Radius(6),
					style.Cursor(style.CursorPointer),
				}
				if !submitting {
					attrs = append(attrs, style.Hover(style.Background(p.CardHover)))
				}
				ui.ButtonBase().Key("move-sess-toggle-custom").
					Style(attrs...).
					Label(toggleLbl).
					Disabled(submitting).
					OnClick(func() {
						if submitting {
							return
						}
						s.moveSess.mu.Lock()
						s.moveSess.useCustomPath = !s.moveSess.useCustomPath
						s.moveSess.workspace = ""
						s.moveSess.syncEpoch++
						s.moveSess.mu.Unlock()
						s.bumpModal()
					}).
					Children(func() {
						ui.Text(toggleLbl).Style(style.FontSize(11.5), style.TextColor(p.Orange))
					})
			}

			ui.Text("将同步更新原生工作区归属并释放旧会话连接；下次发送消息时将在目标项目目录下继续执行。").
				Style(style.FontSize(11), style.TextColor(p.Muted))

			if submitErr != "" {
				ui.Text(submitErr).Style(style.FontSize(11.5), style.TextColor(p.Red))
			}
		})

		ui.Row().Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(8), style.Margin(4, 0, 0, 0)).Children(func() {
			ui.ButtonBase().Key("move-sess-cancel").
				Style(
					style.Height(30),
					style.Padding(0, 12),
					style.Radius(7),
					style.Background(func() style.Color { return s.modalPalette().CardBg }),
					style.BorderWidth(1),
					style.BorderColor(func() style.Color { return s.modalPalette().Border }),
					style.Align(style.Center),
					style.Cursor(style.CursorPointer),
					style.Hover(style.Background(theme.ColorCardHover)),
				).
				Label("取消移动").
				Disabled(isSubmitting).
				OnClick(func() {
					s.moveSess.mu.Lock()
					if !s.moveSess.submitting {
						s.moveSess.open = false
					}
					s.moveSess.mu.Unlock()
					s.bumpModal()
				}).
				Children(func() {
					ui.Text("取消").Style(
						style.FontSize(12),
						style.TextColor(func() style.Color { return s.modalPalette().Ink }),
					)
				})

			ui.ButtonBase().Key("move-sess-submit").
				Style(
					style.Height(30),
					style.Padding(0, 14),
					style.Radius(7),
					style.Background(func() style.Color { return s.modalPalette().Orange }),
					style.Align(style.Center),
					style.Cursor(style.CursorPointer),
					style.Disabled(style.Opacity(0.5)),
				).
				Label("确认移动").
				Disabled(func() bool { return !canSubmit.Get() }).
				OnClick(func() {
					if canSubmit.Peek() {
						s.submitMoveSession()
					}
				}).
				Children(func() {
					ui.Text("确认移动").Style(
						style.FontSize(12),
						style.FontWeight(600),
						style.TextColor(func() style.Color { return s.modalPalette().SubmitInk }),
					)
				})
		})
	})
}

// =========================================================================
// 4. DeleteSessionWorktreeModal (1:1 SessionRail.tsx:803-903 & 2348-2394)
// =========================================================================

type delSessModalState struct {
	mu sync.Mutex

	open          bool
	session       api.Session
	isLinkedWT    bool
	otherSessions int
	probing       bool
	dirty         bool
	changedFiles  int
	probeSeq      uint64

	removeWorktree bool
	deleteBranch   bool
	forceWorktree  bool
	submitting     bool
	submitError    string
}

// OpenDeleteSessionModal opens the confirmation modal for deleting a session
// (for both regular sessions and linked Git Worktree sessions with dirty probe & cleanup checkboxes).
func (s *Sidebar) OpenDeleteSessionModal(sess api.Session) {
	s.openDeleteSessionModal(sess, false)
}

func (s *Sidebar) openDeleteSessionModal(sess api.Session, officeSess bool) {
	linked := !officeSess && isLinkedWorktreeSession(sess)
	otherCount := 0
	if linked {
		normWS := normalizeWorkspacePath(sess.Workspace)
		s.store.Read(func(st *state.State) {
			for _, other := range st.Sessions {
				if other.AgentID == sess.AgentID && other.ID == sess.ID {
					continue
				}
				if normalizeAgentEnv(other.ConnectionID) == normalizeAgentEnv(sess.ConnectionID) &&
					normalizeWorkspacePath(other.Workspace) == normWS {
					otherCount++
				}
			}
		})
	}
	shouldProbe := linked && otherCount == 0 && s.client != nil

	s.delSess.mu.Lock()
	s.delSess.open = true
	s.delSess.session = sess
	s.delSess.isLinkedWT = linked
	s.delSess.otherSessions = otherCount
	s.delSess.probing = shouldProbe
	s.delSess.dirty = false
	s.delSess.changedFiles = 0
	s.delSess.removeWorktree = false
	s.delSess.deleteBranch = true
	s.delSess.forceWorktree = false
	s.delSess.submitting = false
	s.delSess.submitError = ""
	s.delSess.probeSeq++
	seq := s.delSess.probeSeq
	s.delSess.mu.Unlock()
	s.requestModalRepaint()

	if shouldProbe {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			rootWS := sess.WorktreeRootWorkspace
			if rootWS == "" {
				rootWS = sess.Workspace
			}
			info, err := s.client.ListGitWorktreesWithStatus(ctx, rootWS, "", sess.ConnectionID, true)
			s.delSess.mu.Lock()
			if seq != s.delSess.probeSeq {
				s.delSess.mu.Unlock()
				return
			}
			s.delSess.probing = false
			if err == nil {
				normTarget := normalizeWorkspacePath(sess.Workspace)
				for _, wt := range info.Worktrees {
					if normalizeWorkspacePath(wt.Path) == normTarget {
						s.delSess.dirty = wt.Dirty
						s.delSess.changedFiles = wt.ChangedFiles
						break
					}
				}
			}
			s.delSess.mu.Unlock()
			s.requestModalRepaint()
		}()
	}
}

func (s *Sidebar) DeleteSessionModalOpen() bool {
	s.delSess.mu.Lock()
	defer s.delSess.mu.Unlock()
	return s.delSess.open
}

func (s *Sidebar) commitDeleteSessionModal() {
	s.delSess.mu.Lock()
	if s.delSess.submitting {
		s.delSess.mu.Unlock()
		return
	}
	sess := s.delSess.session
	wantWT := s.delSess.isLinkedWT && s.delSess.otherSessions == 0 && s.delSess.removeWorktree
	opts := api.DeleteSessionOptions{}
	if wantWT {
		opts = api.DeleteSessionOptions{
			RemoveWorktree:       true,
			DeleteWorktreeBranch: s.delSess.deleteBranch,
			ForceRemoveWorktree:  s.delSess.forceWorktree,
		}
	}
	s.delSess.submitting = true
	s.delSess.submitError = ""
	s.delSess.mu.Unlock()
	s.requestModalRepaint()

	key := sess.Key()
	if s.client == nil {
		s.store.Update(func(st *state.State) {
			delete(st.Sessions, key)
			delete(st.SessionPins, key)
			delete(st.UnreadSessions, key)
			if st.ActiveSessionKey == key {
				st.ActiveSessionKey = ""
			}
		})
		s.delSess.mu.Lock()
		s.delSess.submitting = false
		s.delSess.open = false
		s.delSess.mu.Unlock()
		s.store.PushToast("会话已删除", state.ToastInfo, 2500*time.Millisecond)
		s.requestModalRepaint()
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		res, err := s.client.DeleteSessionDetailed(ctx, sess.ID, sess.AgentID, opts)
		if err != nil {
			s.delSess.mu.Lock()
			s.delSess.submitting = false
			s.delSess.submitError = err.Error()
			s.delSess.mu.Unlock()
			s.store.PushToast("删除会话失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
			s.requestModalRepaint()
			return
		}
		s.store.Update(func(st *state.State) {
			delete(st.Sessions, key)
			delete(st.SessionPins, key)
			delete(st.UnreadSessions, key)
			if st.ActiveSessionKey == key {
				st.ActiveSessionKey = ""
			}
		})
		s.delSess.mu.Lock()
		s.delSess.submitting = false
		s.delSess.open = false
		s.delSess.mu.Unlock()

		if wantWT {
			switch {
			case res.WorktreeRemoved && res.WorktreeBranchDeleted:
				s.store.PushToast("已删除会话并清理对应 Worktree 与本地分支", state.ToastSuccess, 3500*time.Millisecond)
			case res.WorktreeRemoved && res.WorktreeError != "":
				s.store.PushToast("已清理 Worktree 目录（"+res.WorktreeError+"）", state.ToastWarning, 3500*time.Millisecond)
			case res.WorktreeRemoved:
				s.store.PushToast("已删除会话并清理对应 Worktree 目录", state.ToastSuccess, 3500*time.Millisecond)
			case res.WorktreeError != "":
				s.store.PushToast("会话已删除，但 Worktree 未移除："+res.WorktreeError, state.ToastWarning, 4*time.Second)
			default:
				s.store.PushToast("会话已删除", state.ToastInfo, 2500*time.Millisecond)
			}
		} else {
			s.store.PushToast("会话已删除", state.ToastInfo, 2500*time.Millisecond)
		}
		s.requestModalRepaint()
	}()
}

func (s *Sidebar) renderDeleteSessionModal() {
	isOpen := func() bool {
		s.delSess.mu.Lock()
		defer s.delSess.mu.Unlock()
		return s.delSess.open
	}
	canDismiss := func() bool {
		s.delSess.mu.Lock()
		defer s.delSess.mu.Unlock()
		return !s.delSess.submitting
	}
	onDismiss := func() {
		s.delSess.mu.Lock()
		if !s.delSess.submitting {
			s.delSess.open = false
		}
		s.delSess.mu.Unlock()
	}

	renderBraunDialog(s.modalRev(), isOpen, canDismiss, onDismiss, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Background(func() style.Color {
			return s.modalPalette().OverlayBackdrop
		}))
		panel.Key("del-sess-dialog").
			Label("删除会话确认").
			Style(
				style.Width(410),
				style.Padding(18),
				style.Gap(11),
				style.Radius(12),
				style.BorderWidth(1),
				style.Dynamic(func() style.Attr {
					p := s.modalPalette()
					return style.Of(
						style.Background(p.CardBg),
						style.BorderColor(p.BorderStrong),
						style.Shadow(modalPanelShadow(p.Dark)),
					)
				}),
			)

		ui.Dynamic(func() {
			s.modalRev().Track()
			p := s.modalPalette()

			s.delSess.mu.Lock()
			sess := s.delSess.session
			linked := s.delSess.isLinkedWT
			otherCount := s.delSess.otherSessions
			probing := s.delSess.probing
			dirty := s.delSess.dirty
			changedFiles := s.delSess.changedFiles
			removeWT := s.delSess.removeWorktree
			delBranch := s.delSess.deleteBranch
			forceWT := s.delSess.forceWorktree
			submitting := s.delSess.submitting
			submitErr := s.delSess.submitError
			s.delSess.mu.Unlock()

			ui.Text("删除会话？").Style(style.FontSize(14.5), style.FontWeight(650), style.TextColor(p.Ink))
			if linked {
				ui.Textf("确定删除会话「%s」吗？", displaySessionTitle(sess)).Style(style.FontSize(12.5), style.TextColor(p.Muted))
			} else {
				ui.Textf("确定删除会话「%s」吗？此操作无法撤销。", displaySessionTitle(sess)).Style(style.FontSize(12.5), style.TextColor(p.Muted))
			}

			if linked {
				if otherCount > 0 {
					ui.Textf("该独立 Worktree 仍有其他 %d 个会话在使用，将自动保留目录。", otherCount).
						Style(style.FontSize(11.5), style.TextColor(p.Muted))
				} else {
					wtLbl := "同时清理 Worktree 目录"
					if br := strings.TrimSpace(sess.WorktreeBranch); br != "" {
						wtLbl += " (" + br + ")"
					}
					renderModalCheckboxRow(p, "del-sess-rm-wt", removeWT, submitting, false, wtLbl, func(next bool) {
						s.delSess.mu.Lock()
						s.delSess.removeWorktree = next
						s.delSess.mu.Unlock()
						s.bumpModal()
					})
					if removeWT && strings.TrimSpace(sess.WorktreeBranch) != "" {
						ui.Box().Style(style.Width(style.Fill), style.Padding(0, 0, 0, 16)).Children(func() {
							renderModalCheckboxRow(p, "del-sess-rm-br", delBranch, submitting, false,
								"同时删除本地分支 "+strings.TrimSpace(sess.WorktreeBranch), func(next bool) {
									s.delSess.mu.Lock()
									s.delSess.deleteBranch = next
									s.delSess.mu.Unlock()
									s.bumpModal()
								})
						})
					}
					if probing {
						ui.Text("正在检测 Worktree 未提交更改…").Style(style.FontSize(11), style.TextColor(p.Subtle))
					} else if dirty {
						ui.Textf("检测到该 Worktree 有 %d 处未提交修改。", changedFiles).
							Style(style.FontSize(11.5), style.TextColor(p.Amber))
						if removeWT {
							ui.Box().Style(style.Width(style.Fill), style.Padding(0, 0, 0, 16)).Children(func() {
								renderModalCheckboxRow(p, "del-sess-force-wt", forceWT, submitting, true,
									"强制删除未提交修改（将丢弃未提交更改）", func(next bool) {
										s.delSess.mu.Lock()
										s.delSess.forceWorktree = next
										s.delSess.mu.Unlock()
										s.bumpModal()
									})
							})
						}
					}
				}
			}

			if submitErr != "" {
				ui.Text(submitErr).Style(style.FontSize(11.5), style.TextColor(p.Red))
			}

			ui.Row().Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(8), style.Margin(4, 0, 0, 0)).Children(func() {
				cancelAttrs := []style.Attr{
					style.Height(30),
					style.Padding(0, 12),
					style.Radius(7),
					style.Background(p.CardBg),
					style.BorderWidth(1),
					style.BorderColor(p.Border),
					style.Align(style.Center),
					style.Cursor(style.CursorPointer),
				}
				if !submitting {
					cancelAttrs = append(cancelAttrs, style.Hover(style.Background(p.CardHover)))
				}
				ui.ButtonBase().Key("del-sess-cancel").
					Style(cancelAttrs...).
					Label("取消删除会话").
					Disabled(submitting).
					OnClick(func() {
						s.delSess.mu.Lock()
						if !s.delSess.submitting {
							s.delSess.open = false
						}
						s.delSess.mu.Unlock()
						s.bumpModal()
					}).
					Children(func() {
						ui.Text("取消").Style(style.FontSize(12), style.TextColor(p.Ink))
					})

				ui.ButtonBase().Key("del-sess-confirm").
					Style(
						style.Height(30),
						style.Padding(0, 14),
						style.Radius(7),
						style.Background(p.Red),
						style.Align(style.Center),
						style.Cursor(style.CursorPointer),
						style.Disabled(style.Opacity(0.5)),
					).
					Label("确认删除会话").
					Disabled(submitting).
					OnClick(func() {
						if !submitting {
							s.commitDeleteSessionModal()
						}
					}).
					Children(func() {
						lbl := "删除"
						if submitting {
							lbl = "删除中…"
						}
						ui.Text(lbl).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(style.Hex("#FFFFFF")))
					})
			})
		})
	})
}

// =========================================================================
// 5. DeleteProjectModal (1:1 SessionRail.tsx:924-992)
// =========================================================================

type delProjModalState struct {
	mu sync.Mutex

	open           bool
	project        projectGroup
	deleteSessions bool
	submitting     bool
	submitError    string
}

func (s *Sidebar) OpenDeleteProjectModal(proj *projectGroup) {
	if proj == nil {
		return
	}
	if strings.HasPrefix(proj.Key, "unmarked:") && proj.TotalSessions == 0 && len(proj.Sessions) == 0 {
		return
	}
	cp := *proj
	cp.Sessions = append([]api.Session(nil), proj.Sessions...)

	s.delProj.mu.Lock()
	s.delProj.open = true
	s.delProj.project = cp
	s.delProj.deleteSessions = true
	s.delProj.submitting = false
	s.delProj.submitError = ""
	s.delProj.mu.Unlock()
	s.requestModalRepaint()
}

func (s *Sidebar) DeleteProjectModalOpen() bool {
	s.delProj.mu.Lock()
	defer s.delProj.mu.Unlock()
	return s.delProj.open
}

func (s *Sidebar) commitDeleteProject() {
	s.delProj.mu.Lock()
	if s.delProj.submitting {
		s.delProj.mu.Unlock()
		return
	}
	proj := s.delProj.project
	delSessions := s.delProj.deleteSessions
	s.delProj.submitting = true
	s.delProj.submitError = ""
	s.delProj.mu.Unlock()
	s.requestModalRepaint()

	var projectID, sourceID string
	if strings.HasPrefix(proj.Key, "project:") {
		parts := strings.SplitN(strings.TrimPrefix(proj.Key, "project:"), "\x00", 2)
		if len(parts) == 2 {
			sourceID = parts[0]
			projectID = parts[1]
		}
	}
	if projectID == "" {
		projectID = proj.ProjectID
	}
	if sourceID == "" {
		sourceID = proj.SourceID
	}

	sessKeys := make([]api.SessionKeyRef, 0, len(proj.Sessions))
	for _, sess := range proj.Sessions {
		sessKeys = append(sessKeys, api.SessionKeyRef{AgentID: sess.AgentID, ID: sess.ID})
	}

	applyLocalDelete := func(deleted []api.SessionKeyRef) {
		var nextSelect *api.Session
		s.store.Update(func(st *state.State) {
			activeWasDeleted := false
			if delSessions {
				targets := deleted
				if len(targets) == 0 {
					targets = sessKeys
				}
				for _, ref := range targets {
					k := api.ScopeKey(ref.AgentID, ref.ID)
					delete(st.Sessions, k)
					delete(st.SessionPins, k)
					delete(st.UnreadSessions, k)
					if st.ActiveSessionKey == k {
						activeWasDeleted = true
						st.ActiveSessionKey = ""
					}
				}
			}
			// Remove matching projects from catalog
			kept := make([]api.Project, 0, len(st.Projects))
			for _, pItem := range st.Projects {
				match := pItem.ID == proj.Key ||
					(proj.CatalogID != "" && pItem.ID == proj.CatalogID) ||
					(projectID != "" && pItem.ProjectID == projectID) ||
					(proj.Workspace != "" && normalizeWorkspacePath(pItem.Workspace) == normalizeWorkspacePath(proj.Workspace))
				if !match {
					kept = append(kept, pItem)
				}
			}
			st.Projects = kept
			delete(st.PinnedProjects, proj.Key)
			delete(st.ProjectAppearances, proj.Key)
			if len(st.ProjectOrder) > 0 {
				ord := make([]string, 0, len(st.ProjectOrder))
				for _, k := range st.ProjectOrder {
					if k != proj.Key && k != proj.CatalogID {
						ord = append(ord, k)
					}
				}
				st.ProjectOrder = ord
			}
			if activeWasDeleted {
				for _, rem := range st.Sessions {
					if !state.IsHiddenRailSession(rem) {
						cp := rem
						nextSelect = &cp
						break
					}
				}
			}
		})
		if nextSelect != nil {
			s.store.SetActiveSession(nextSelect.AgentID, nextSelect.ID)
			if s.cb.OnSelectSession != nil {
				s.cb.OnSelectSession(nextSelect.AgentID, nextSelect.ID)
			}
		}
	}

	if s.client == nil {
		applyLocalDelete(sessKeys)
		s.delProj.mu.Lock()
		s.delProj.submitting = false
		s.delProj.open = false
		s.delProj.mu.Unlock()
		s.store.PushToast("已删除项目「"+proj.Label+"」", state.ToastInfo, 2500*time.Millisecond)
		s.requestModalRepaint()
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		delFlag := delSessions
		projKey := proj.CatalogID
		if projKey == "" {
			projKey = proj.Key
		}
		res, err := s.client.DeleteProjectFull(ctx, api.DeleteProjectFullRequest{
			ProjectKey:     projKey,
			ProjectID:      projectID,
			SourceID:       sourceID,
			Workspace:      proj.Workspace,
			SessionKeys:    sessKeys,
			DeleteSessions: &delFlag,
		})
		if err != nil {
			s.delProj.mu.Lock()
			s.delProj.submitting = false
			s.delProj.submitError = err.Error()
			s.delProj.mu.Unlock()
			s.store.PushToast("删除项目失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
			s.requestModalRepaint()
			return
		}
		applyLocalDelete(res.DeletedSessions)
		s.delProj.mu.Lock()
		s.delProj.submitting = false
		s.delProj.open = false
		s.delProj.mu.Unlock()
		s.store.PushToast("已删除项目「"+proj.Label+"」", state.ToastSuccess, 3*time.Second)
		s.requestModalRepaint()
	}()
}

func (s *Sidebar) renderDeleteProjectModal() {
	isOpen := func() bool {
		s.delProj.mu.Lock()
		defer s.delProj.mu.Unlock()
		return s.delProj.open
	}
	canDismiss := func() bool {
		s.delProj.mu.Lock()
		defer s.delProj.mu.Unlock()
		return !s.delProj.submitting
	}
	onDismiss := func() {
		s.delProj.mu.Lock()
		if !s.delProj.submitting {
			s.delProj.open = false
		}
		s.delProj.mu.Unlock()
	}

	renderBraunDialog(s.modalRev(), isOpen, canDismiss, onDismiss, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Background(func() style.Color {
			return s.modalPalette().OverlayBackdrop
		}))
		panel.Key("del-proj-dialog").
			Label("删除项目确认").
			Style(
				style.Width(400),
				style.Padding(18),
				style.Gap(11),
				style.Radius(12),
				style.BorderWidth(1),
				style.Dynamic(func() style.Attr {
					p := s.modalPalette()
					return style.Of(
						style.Background(p.CardBg),
						style.BorderColor(p.BorderStrong),
						style.Shadow(modalPanelShadow(p.Dark)),
					)
				}),
			)

		ui.Dynamic(func() {
			s.modalRev().Track()
			p := s.modalPalette()

			s.delProj.mu.Lock()
			proj := s.delProj.project
			delSessions := s.delProj.deleteSessions
			submitting := s.delProj.submitting
			submitErr := s.delProj.submitError
			s.delProj.mu.Unlock()

			sessCount := proj.TotalSessions
			if len(proj.Sessions) > sessCount {
				sessCount = len(proj.Sessions)
			}

			title := "删除项目？"
			if strings.HasPrefix(proj.Key, "unmarked:") {
				title = "清空未标记会话？"
			}
			ui.Text(title).Style(style.FontSize(14.5), style.FontWeight(650), style.TextColor(p.Ink))
			ui.Textf("确定删除项目「%s」吗？", proj.Label).Style(style.FontSize(12.5), style.TextColor(p.Muted))
			if proj.Workspace != "" {
				ui.Text(proj.Workspace).Style(style.FontSize(11), style.Font("monospace"), style.TextColor(p.Subtle))
			}

			if sessCount > 0 {
				renderModalCheckboxRow(
					p, "del-proj-with-sessions",
					delSessions, submitting, true,
					fmt.Sprintf("同时删除项目下所有会话（%d 个）", sessCount),
					func(next bool) {
						s.delProj.mu.Lock()
						s.delProj.deleteSessions = next
						s.delProj.mu.Unlock()
						s.bumpModal()
					},
				)
			}

			if submitErr != "" {
				ui.Text(submitErr).Style(style.FontSize(11.5), style.TextColor(p.Red))
			}

			ui.Row().Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(8), style.Margin(4, 0, 0, 0)).Children(func() {
				cancelAttrs := []style.Attr{
					style.Height(30),
					style.Padding(0, 12),
					style.Radius(7),
					style.Background(p.CardBg),
					style.BorderWidth(1),
					style.BorderColor(p.Border),
					style.Align(style.Center),
					style.Cursor(style.CursorPointer),
				}
				if !submitting {
					cancelAttrs = append(cancelAttrs, style.Hover(style.Background(p.CardHover)))
				}
				ui.ButtonBase().Key("del-proj-cancel").
					Style(cancelAttrs...).
					Label("取消删除项目").
					Disabled(submitting).
					OnClick(func() {
						s.delProj.mu.Lock()
						if !s.delProj.submitting {
							s.delProj.open = false
						}
						s.delProj.mu.Unlock()
						s.bumpModal()
					}).
					Children(func() {
						ui.Text("取消").Style(style.FontSize(12), style.TextColor(p.Ink))
					})

				ui.ButtonBase().Key("del-proj-confirm").
					Style(
						style.Height(30),
						style.Padding(0, 14),
						style.Radius(7),
						style.Background(p.Red),
						style.Align(style.Center),
						style.Cursor(style.CursorPointer),
						style.Disabled(style.Opacity(0.5)),
					).
					Label("确认删除项目").
					Disabled(submitting).
					OnClick(func() {
						if !submitting {
							s.commitDeleteProject()
						}
					}).
					Children(func() {
						lbl := "删除"
						if submitting {
							lbl = "删除中…"
						}
						ui.Text(lbl).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(style.Hex("#FFFFFF")))
					})
			})
		})
	})
}

// =========================================================================
// 6. BatchConfirmModal (Batch Archive & Batch Delete, 1:1 SessionRail.tsx)
// =========================================================================

type batchConfirmModalState struct {
	mu sync.Mutex

	open        bool
	kind        string // "archive" | "delete"
	sessions    []api.Session
	skippedBusy int
	submitting  bool
	submitError string
}

func (s *Sidebar) OpenBatchArchiveModal(targets []api.Session, skippedBusy int) {
	if len(targets) == 0 {
		return
	}
	s.batchConfirm.mu.Lock()
	s.batchConfirm.open = true
	s.batchConfirm.kind = "archive"
	s.batchConfirm.sessions = append([]api.Session(nil), targets...)
	s.batchConfirm.skippedBusy = skippedBusy
	s.batchConfirm.submitting = false
	s.batchConfirm.submitError = ""
	s.batchConfirm.mu.Unlock()
	s.requestModalRepaint()
}

func (s *Sidebar) OpenBatchDeleteModal(targets []api.Session) {
	if len(targets) == 0 {
		return
	}
	s.batchConfirm.mu.Lock()
	s.batchConfirm.open = true
	s.batchConfirm.kind = "delete"
	s.batchConfirm.sessions = append([]api.Session(nil), targets...)
	s.batchConfirm.skippedBusy = 0
	s.batchConfirm.submitting = false
	s.batchConfirm.submitError = ""
	s.batchConfirm.mu.Unlock()
	s.requestModalRepaint()
}

func (s *Sidebar) BatchConfirmModalOpen() bool {
	s.batchConfirm.mu.Lock()
	defer s.batchConfirm.mu.Unlock()
	return s.batchConfirm.open
}

func (s *Sidebar) commitBatchAction() {
	s.batchConfirm.mu.Lock()
	if s.batchConfirm.submitting {
		s.batchConfirm.mu.Unlock()
		return
	}
	kind := s.batchConfirm.kind
	targets := append([]api.Session(nil), s.batchConfirm.sessions...)
	s.batchConfirm.submitting = true
	s.batchConfirm.submitError = ""
	s.batchConfirm.mu.Unlock()
	s.requestModalRepaint()

	if kind == "archive" {
		if s.client == nil {
			s.store.Update(func(st *state.State) {
				nowISO := time.Now().UTC().Format(time.RFC3339)
				for _, sess := range targets {
					k := sess.Key()
					if cur, ok := st.Sessions[k]; ok {
						cur.Archived = true
						cur.ArchivedAt = nowISO
						st.Sessions[k] = cur
					}
					delete(st.UnreadSessions, k)
				}
			})
			s.exitBatchMode()
			s.batchConfirm.mu.Lock()
			s.batchConfirm.submitting = false
			s.batchConfirm.open = false
			s.batchConfirm.mu.Unlock()
			s.store.PushToast(fmt.Sprintf("已归档 %d 个会话", len(targets)), state.ToastSuccess, 3*time.Second)
			s.requestModalRepaint()
			return
		}
		go func() {
			var archived []api.Session
			var firstErr string
			for _, sess := range targets {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				res, err := s.client.ArchiveSession(ctx, sess.ID, sess.AgentID, true)
				cancel()
				if err != nil {
					if firstErr == "" {
						firstErr = err.Error()
					}
					continue
				}
				if res.ID == "" {
					res = sess
				}
				res.Archived = true
				archived = append(archived, res)
			}
			if len(archived) > 0 {
				s.store.Update(func(st *state.State) {
					for _, sess := range archived {
						k := sess.Key()
						st.Sessions[k] = sess
						delete(st.UnreadSessions, k)
					}
				})
			}
			s.batchConfirm.mu.Lock()
			s.batchConfirm.submitting = false
			s.batchConfirm.open = false
			s.batchConfirm.mu.Unlock()
			if firstErr == "" {
				s.exitBatchMode()
				s.store.PushToast(fmt.Sprintf("已归档 %d 个会话并释放内存，Token 统计保留", len(archived)), state.ToastSuccess, 3*time.Second)
			} else if len(archived) > 0 {
				s.store.PushToast(fmt.Sprintf("已归档 %d 个会话，部分失败：%s", len(archived), firstErr), state.ToastWarning, 3500*time.Millisecond)
			} else {
				s.store.PushToast("批量归档失败："+firstErr, state.ToastError, 3500*time.Millisecond)
			}
			s.requestModalRepaint()
		}()
		return
	}

	// Batch Delete
	refs := make([]api.SessionKeyRef, 0, len(targets))
	for _, sess := range targets {
		refs = append(refs, api.SessionKeyRef{AgentID: sess.AgentID, ID: sess.ID})
	}
	applyBatchDelete := func(deleted []api.SessionKeyRef) {
		var nextSelect *api.Session
		s.store.Update(func(st *state.State) {
			activeDeleted := false
			for _, ref := range deleted {
				k := api.ScopeKey(ref.AgentID, ref.ID)
				delete(st.Sessions, k)
				delete(st.SessionPins, k)
				delete(st.UnreadSessions, k)
				if st.ActiveSessionKey == k {
					activeDeleted = true
					st.ActiveSessionKey = ""
				}
			}
			if activeDeleted {
				for _, rem := range st.Sessions {
					if !state.IsHiddenRailSession(rem) {
						cp := rem
						nextSelect = &cp
						break
					}
				}
			}
		})
		if nextSelect != nil {
			s.store.SetActiveSession(nextSelect.AgentID, nextSelect.ID)
			if s.cb.OnSelectSession != nil {
				s.cb.OnSelectSession(nextSelect.AgentID, nextSelect.ID)
			}
		}
	}
	if s.client == nil {
		applyBatchDelete(refs)
		s.exitBatchMode()
		s.batchConfirm.mu.Lock()
		s.batchConfirm.submitting = false
		s.batchConfirm.open = false
		s.batchConfirm.mu.Unlock()
		s.store.PushToast(fmt.Sprintf("已删除 %d 个会话", len(refs)), state.ToastInfo, 3*time.Second)
		s.requestModalRepaint()
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		res, err := s.client.BatchDeleteSessions(ctx, refs)
		if err != nil {
			s.batchConfirm.mu.Lock()
			s.batchConfirm.submitting = false
			s.batchConfirm.submitError = err.Error()
			s.batchConfirm.mu.Unlock()
			s.store.PushToast("批量删除失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
			s.requestModalRepaint()
			return
		}
		deleted := res.Deleted
		if len(deleted) == 0 && len(res.Failed) == 0 {
			deleted = refs
		}
		applyBatchDelete(deleted)
		s.exitBatchMode()
		s.batchConfirm.mu.Lock()
		s.batchConfirm.submitting = false
		s.batchConfirm.open = false
		s.batchConfirm.mu.Unlock()
		s.store.PushToast(fmt.Sprintf("已成功删除 %d 个会话", len(deleted)), state.ToastSuccess, 3*time.Second)
		s.requestModalRepaint()
	}()
}

func (s *Sidebar) renderBatchConfirmModal() {
	isOpen := func() bool {
		s.batchConfirm.mu.Lock()
		defer s.batchConfirm.mu.Unlock()
		return s.batchConfirm.open
	}
	canDismiss := func() bool {
		s.batchConfirm.mu.Lock()
		defer s.batchConfirm.mu.Unlock()
		return !s.batchConfirm.submitting
	}
	onDismiss := func() {
		s.batchConfirm.mu.Lock()
		if !s.batchConfirm.submitting {
			s.batchConfirm.open = false
		}
		s.batchConfirm.mu.Unlock()
	}

	renderBraunDialog(s.modalRev(), isOpen, canDismiss, onDismiss, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Background(func() style.Color {
			return s.modalPalette().OverlayBackdrop
		}))
		panel.Key("batch-confirm-dialog").
			Label("批量操作确认").
			Style(
				style.Width(390),
				style.Padding(18),
				style.Gap(11),
				style.Radius(12),
				style.BorderWidth(1),
				style.Dynamic(func() style.Attr {
					p := s.modalPalette()
					return style.Of(
						style.Background(p.CardBg),
						style.BorderColor(p.BorderStrong),
						style.Shadow(modalPanelShadow(p.Dark)),
					)
				}),
			)

		ui.Dynamic(func() {
			s.modalRev().Track()
			p := s.modalPalette()

			s.batchConfirm.mu.Lock()
			kind := s.batchConfirm.kind
			count := len(s.batchConfirm.sessions)
			skipped := s.batchConfirm.skippedBusy
			submitting := s.batchConfirm.submitting
			submitErr := s.batchConfirm.submitError
			s.batchConfirm.mu.Unlock()

			if kind == "archive" {
				ui.Text("批量归档会话？").Style(style.FontSize(14.5), style.FontWeight(650), style.TextColor(p.Ink))
				msg := fmt.Sprintf("确定归档选中的 %d 个会话吗？归档后将释放运行内存，历史记录与 Token 统计保留。", count)
				if skipped > 0 {
					msg = fmt.Sprintf("确定归档选中的 %d 个空闲会话吗？（将跳过 %d 个运行中或等待审批的会话）", count, skipped)
				}
				ui.Text(msg).Style(style.FontSize(12.5), style.TextColor(p.Muted))
			} else {
				ui.Text("批量删除会话？").Style(style.FontSize(14.5), style.FontWeight(650), style.TextColor(p.Ink))
				ui.Textf("确定删除选中的 %d 个会话吗？此操作将永久移除这些会话且无法撤销。", count).
					Style(style.FontSize(12.5), style.TextColor(p.Muted))
			}

			if submitErr != "" {
				ui.Text(submitErr).Style(style.FontSize(11.5), style.TextColor(p.Red))
			}

			ui.Row().Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(8), style.Margin(4, 0, 0, 0)).Children(func() {
				cancelAttrs := []style.Attr{
					style.Height(30),
					style.Padding(0, 12),
					style.Radius(7),
					style.Background(p.CardBg),
					style.BorderWidth(1),
					style.BorderColor(p.Border),
					style.Align(style.Center),
					style.Cursor(style.CursorPointer),
				}
				if !submitting {
					cancelAttrs = append(cancelAttrs, style.Hover(style.Background(p.CardHover)))
				}
				ui.ButtonBase().Key("batch-confirm-cancel").
					Style(cancelAttrs...).
					Label("取消批量操作").
					Disabled(submitting).
					OnClick(func() {
						s.batchConfirm.mu.Lock()
						if !s.batchConfirm.submitting {
							s.batchConfirm.open = false
						}
						s.batchConfirm.mu.Unlock()
						s.bumpModal()
					}).
					Children(func() {
						ui.Text("取消").Style(style.FontSize(12), style.TextColor(p.Ink))
					})

				okBg := p.Red
				okLabel := "确认删除"
				if kind == "archive" {
					okBg = p.Blue
					okLabel = "确认归档"
				}
				ui.ButtonBase().Key("batch-confirm-ok").
					Style(
						style.Height(30),
						style.Padding(0, 14),
						style.Radius(7),
						style.Background(okBg),
						style.Align(style.Center),
						style.Cursor(style.CursorPointer),
						style.Disabled(style.Opacity(0.5)),
					).
					Label(okLabel).
					Disabled(submitting).
					OnClick(func() {
						if !submitting {
							s.commitBatchAction()
						}
					}).
					Children(func() {
						ui.Text(okLabel).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(style.Hex("#FFFFFF")))
					})
			})
		})
	})
}
