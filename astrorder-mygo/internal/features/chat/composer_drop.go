package chat

import (
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// maxDroppedFileBytes caps each local file dropped onto the chat workspace or composer at 20 MiB.
const maxDroppedFileBytes int64 = 20 << 20

func composerDropOptions() transfer.DropOptions {
	return transfer.DropOptions{
		Formats: []transfer.Format{transfer.FileList, transfer.URIList},
	}
}

func normalizeDroppedFilePath(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(s), "file://") {
		if u, err := url.Parse(s); err == nil {
			p := u.Path
			if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
				p = "//" + u.Host + p
			}
			// Handle Windows file:///C:/path/to/file -> C:/path/to/file
			if len(p) >= 3 && p[0] == '/' && ((p[1] >= 'A' && p[1] <= 'Z') || (p[1] >= 'a' && p[1] <= 'z')) && p[2] == ':' {
				p = p[1:]
			}
			s = p
		}
	}
	return filepath.Clean(s)
}

func droppedPathKey(cleanPath string) string {
	if runtime.GOOS == "windows" {
		return strings.ToLower(cleanPath)
	}
	return cleanPath
}

func readDroppedFileLimited(cleanPath string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(cleanPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	return data, nil
}

// HandleDroppedFiles validates and stages locally dropped files (images, text/code,
// and documents up to 20 MiB each), skipping directories and deduplicating by path/name,
// focuses the chat composer, and pushes a crisp feedback toast. Returns the count of
// newly staged files.
func (v *View) HandleDroppedFiles(paths []string) int {
	if v == nil || len(paths) == 0 {
		return 0
	}

	seenPaths := make(map[string]bool, len(paths))
	seenNames := make(map[string]bool, len(paths))
	if v.store != nil {
		v.store.Read(func(st *state.State) {
			for _, att := range st.Composer.Attachments {
				if sp := normalizeDroppedFilePath(att.Attachment.SourcePath); sp != "" {
					seenPaths[droppedPathKey(sp)] = true
				}
				if nk := strings.ToLower(strings.TrimSpace(att.Attachment.Name)); nk != "" {
					seenNames[nk] = true
				}
			}
		})
	}

	var (
		added      int
		skippedDir int
		skippedDup int
		errCount   int
		firstErr   string
	)
	recordErr := func(msg string) {
		errCount++
		if firstErr == "" {
			firstErr = msg
		}
	}

	for _, rawPath := range paths {
		clean := normalizeDroppedFilePath(rawPath)
		if clean == "" {
			continue
		}
		pk := droppedPathKey(clean)
		if seenPaths[pk] {
			skippedDup++
			continue
		}

		base := filepath.Base(clean)
		if base == "" || base == "." || base == string(filepath.Separator) {
			base = clean
		}
		nk := strings.ToLower(strings.TrimSpace(base))

		info, err := os.Stat(clean)
		if err != nil {
			recordErr("无法读取拖放文件：" + base)
			continue
		}
		if info.IsDir() {
			skippedDir++
			continue
		}
		if !info.Mode().IsRegular() {
			recordErr("不支持拖放该文件类型：" + base)
			continue
		}
		if info.Size() == 0 {
			recordErr("拖放文件为空：" + base)
			continue
		}
		if info.Size() > maxDroppedFileBytes {
			recordErr(fmt.Sprintf("文件超过 20 MB 上限：%s", base))
			continue
		}
		if seenNames[nk] {
			skippedDup++
			continue
		}

		data, err := readDroppedFileLimited(clean, maxDroppedFileBytes)
		if err != nil {
			recordErr("无法读取拖放文件：" + base)
			continue
		}
		if len(data) == 0 {
			recordErr("拖放文件为空：" + base)
			continue
		}
		if int64(len(data)) > maxDroppedFileBytes {
			recordErr(fmt.Sprintf("文件超过 20 MB 上限：%s", base))
			continue
		}

		mediaType := detectMediaType(base, data)
		v.stageAttachmentBytes(base, mediaType, clean, data)
		seenPaths[pk] = true
		seenNames[nk] = true
		added++
	}

	if added > 0 {
		v.pendingComposerFocus.Store(true)
		if v.store != nil {
			v.store.PushToast(fmt.Sprintf("已添加 %d 个拖放文件", added), state.ToastSuccess, 2500*time.Millisecond)
			if errCount > 0 && firstErr != "" {
				v.store.PushToast(firstErr, state.ToastWarning, 3*time.Second)
			}
		}
		v.invalidate()
		return added
	}

	if v.store != nil {
		switch {
		case errCount > 0 && firstErr != "":
			v.store.PushToast(firstErr, state.ToastError, 3500*time.Millisecond)
			v.invalidate()
		case skippedDir > 0:
			v.store.PushToast("暂不支持直接拖放文件夹，请拖放文件", state.ToastWarning, 3*time.Second)
			v.invalidate()
		case skippedDup > 0:
			v.store.PushToast("拖放文件已在附件列表中", state.ToastInfo, 2500*time.Millisecond)
			v.invalidate()
		}
	}
	return 0
}

// handleElementFileDrop wires MyGo's native FileDragOver / DroppedFiles and DataDragOver / DropData
// APIs onto a chat drop target element, returning whether files are currently hovering over it.
func (v *View) handleElementFileDrop(c *ui.Context, el ui.Element) bool {
	dropOpts := composerDropOptions()
	_, dataDragOver := ui.DataDragOver(el, dropOpts)
	dragOver := el.FileDragOver() || dataDragOver

	var dropped []string
	if files := el.DroppedFiles(); len(files) > 0 {
		dropped = files
	}
	if drop, ok := ui.DropData(el, dropOpts); ok {
		if paths, err := drop.Data.Files(); err == nil && len(paths) > 0 && len(dropped) == 0 {
			dropped = paths
		}
	}
	if len(dropped) > 0 {
		if v.HandleDroppedFiles(dropped) > 0 && c != nil {
			v.composerInputHandle.Focus(c)
		}
	}
	return dragOver
}

// renderWorkspaceDropOverlay draws a crisp Braun dashed dropzone highlight across the chat
// workspace when files are dragged over the stream area.
func (v *View) renderWorkspaceDropOverlay(c *ui.Context, p theme.Palette) {
	scrim := ui.RGBA(255, 250, 244, 0.84)
	cardShadow := ui.RGBA(15, 23, 42, 0.14)
	if p.Dark {
		scrim = ui.RGBA(20, 22, 27, 0.84)
		cardShadow = ui.RGBA(0, 0, 0, 0.45)
	}
	ui.Box(c.Key("chat-workspace-drop-overlay")).
		Absolute().
		Left(14).
		Top(14).
		Right(14).
		Bottom(14).
		Radius(16).
		Background(scrim).
		Border(2, p.Orange).
		BorderStyle(ui.BorderDashed).
		Center().
		Children(func() {
			ui.Column(c).
				Padding(18, 26).
				Gap(8).
				Radius(14).
				Background(p.CardBg).
				Border(1.5, p.Orange).
				Shadow(0, 10, 28, -6, cardShadow).
				AlignItems(ui.Center).
				Children(func() {
					ui.Box(c).
						Size(40, 40).
						Radius(11).
						Background(p.OrangeSoft).
						Center().
						Children(func() {
							svgIcon(c, "paperclip", 20, p.Orange)
						})
					ui.Text(c, "释放以添加文件到当前对话").
						FontSize(14.5).
						FontWeight(650).
						TextColor(p.Ink).
						SingleLine()
					ui.Text(c, "支持图片、代码与文档 · 单文件上限 20 MB").
						FontSize(12).
						TextColor(p.Muted).
						SingleLine()
				})
		})
}

// renderComposerDropOverlay draws a crisp Braun dashed dropzone highlight inside the composer card
// when files are dragged directly over the composer.
func (v *View) renderComposerDropOverlay(c *ui.Context, p theme.Palette) {
	tint := ui.RGBA(255, 247, 237, 0.92)
	if p.Dark {
		tint = ui.RGBA(34, 24, 18, 0.90)
	}
	ui.Row(c.Key("chat-composer-drop-overlay")).
		Absolute().
		Left(0).
		Top(0).
		Right(0).
		Bottom(0).
		Radius(14).
		Background(tint).
		Justify(ui.Center).
		AlignItems(ui.Center).
		Gap(10).
		Children(func() {
			ui.Box(c).
				Size(32, 32).
				Radius(9).
				Background(p.OrangeSoft).
				Center().
				Children(func() {
					svgIcon(c, "paperclip", 17, p.Orange)
				})
			ui.Column(c).Gap(2).Children(func() {
				ui.Text(c, "释放以添加图片或文件附件").
					FontSize(13.5).
					FontWeight(650).
					TextColor(p.Orange).
					SingleLine()
				ui.Text(c, "支持 PNG / JPG / WebP / GIF / BMP、代码与文档（≤ 20 MB）").
					FontSize(11).
					TextColor(p.Muted).
					SingleLine()
			})
		})
}

// handleElementSessionDrop wires MyGo's typed in-window drag-and-drop (ui.DragOver / ui.Drop)
// for SessionDragPayload dragged from the Sidebar onto the Chat Composer.
func (v *View) handleElementSessionDrop(c *ui.Context, el ui.Element) (state.SessionDragPayload, bool) {
	dragged, over := ui.DragOver[state.SessionDragPayload](el)
	if dropped, ok := ui.Drop[state.SessionDragPayload](el); ok {
		if v.store != nil {
			v.store.SetActiveSessionDrag(nil)
		}
		v.AddSessionRef(state.ComposerSessionRef{
			Key:     dropped.Key,
			AgentID: dropped.AgentID,
			ID:      dropped.ID,
			Title:   dropped.Title,
		})
		if c != nil {
			v.composerInputHandle.Focus(c)
		}
	}
	return dragged, over
}

// renderComposerSessionDropOverlay draws the Braun dashed drop highlight inside the Composer
// when a Sidebar session is dragged over it ("松开以引用会话：<title>").
func (v *View) renderComposerSessionDropOverlay(c *ui.Context, p theme.Palette, dragged state.SessionDragPayload) {
	tint := ui.RGBA(255, 247, 237, 0.93)
	if p.Dark {
		tint = ui.RGBA(34, 24, 18, 0.91)
	}
	title := strings.TrimSpace(dragged.Title)
	if title == "" {
		title = "未命名会话"
	}
	ui.Row(c.Key("chat-composer-session-drop-overlay")).
		Absolute().
		Left(0).
		Top(0).
		Right(0).
		Bottom(0).
		Radius(14).
		Background(tint).
		Justify(ui.Center).
		AlignItems(ui.Center).
		Gap(10).
		Children(func() {
			ui.Box(c).
				Size(32, 32).
				Radius(9).
				Background(p.OrangeSoft).
				Center().
				Children(func() {
					if bmp := theme.AgentBrandBitmap(dragged.AgentKind, p.Dark); bmp != nil {
						ui.Image(c, bmp).Size(18, 18).Fit(ui.Contain)
					} else {
						svgIcon(c, "chat", 17, p.Orange)
					}
				})
			ui.Column(c).Gap(2).MaxWidth(360).Children(func() {
				ui.Text(c, "松开以引用会话："+title).
					FontSize(13.5).
					FontWeight(650).
					TextColor(p.Orange).
					SingleLine().
					Ellipsis("…")
				ui.Text(c, "发送时将附带该会话的星序引用键，Agent 可按需读取上下文").
					FontSize(11).
					TextColor(p.Muted).
					SingleLine()
			})
		})
}
