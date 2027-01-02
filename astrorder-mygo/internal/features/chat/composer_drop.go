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

	"github.com/egoist/mygo/style"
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
	return v.stageLocalFiles(paths, "拖放")
}

// stageLocalFiles is the unified local-file validation and staging pipeline shared by
// drag-and-drop, the "+" file picker (AttachFiles), and clipboard file paste (CHAT-P1-07).
// It enforces os.Stat before reading, rejects directories/non-regular/empty/>20MiB files,
// deduplicates against existing composer attachments, and surfaces clear feedback toasts.
func (v *View) stageLocalFiles(paths []string, sourceLabel string) int {
	if v == nil || len(paths) == 0 {
		return 0
	}
	if strings.TrimSpace(sourceLabel) == "" {
		sourceLabel = "附件"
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
			recordErr("无法读取" + sourceLabel + "文件：" + base)
			continue
		}
		if info.IsDir() {
			skippedDir++
			continue
		}
		if !info.Mode().IsRegular() {
			recordErr("不支持添加该文件类型：" + base)
			continue
		}
		if info.Size() == 0 {
			recordErr(sourceLabel + "文件为空：" + base)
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
			recordErr("无法读取" + sourceLabel + "文件：" + base)
			continue
		}
		if len(data) == 0 {
			recordErr(sourceLabel + "文件为空：" + base)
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
			switch sourceLabel {
			case "拖放":
				v.store.PushToast(fmt.Sprintf("已添加 %d 个拖放文件", added), state.ToastSuccess, 2500*time.Millisecond)
			case "剪贴板":
				v.store.PushToast(fmt.Sprintf("已从剪贴板添加 %d 个文件附件", added), state.ToastSuccess, 2500*time.Millisecond)
			default:
				v.store.PushToast(fmt.Sprintf("已添加 %d 个附件", added), state.ToastSuccess, 2500*time.Millisecond)
			}
			if errCount > 0 && firstErr != "" {
				v.store.PushToast(firstErr, state.ToastWarning, 3500*time.Millisecond)
			} else if skippedDir > 0 {
				v.store.PushToast("已跳过文件夹（仅支持添加文件）", state.ToastWarning, 3*time.Second)
			}
		}
		v.composerRev.Notify()
		return added
	}

	if v.store != nil {
		switch {
		case errCount > 0 && firstErr != "":
			v.store.PushToast(firstErr, state.ToastError, 3500*time.Millisecond)
			v.composerRev.Notify()
		case skippedDir > 0:
			v.store.PushToast("暂不支持直接添加文件夹，请选择文件", state.ToastWarning, 3*time.Second)
			v.composerRev.Notify()
		case skippedDup > 0:
			v.store.PushToast("文件已在附件列表中", state.ToastInfo, 2500*time.Millisecond)
			v.composerRev.Notify()
		}
	}
	return 0
}

// wireElementFileDrop wires MyGo 1.0's native OnFileDragOver / OnFileDrop and
// OnDataDragOver / OnDataDrop callbacks onto a chat drop target element.
func (v *View) wireElementFileDrop(el ui.Element, overSig *ui.Signal[bool]) {
	if v == nil || !el.Valid() {
		return
	}
	dropOpts := composerDropOptions()
	var fileOver, dataOver bool
	syncOver := func() {
		if overSig != nil {
			overSig.Set(fileOver || dataOver)
		}
	}
	el.OnFileDragOver(func(over bool) {
		fileOver = over
		syncOver()
	})
	el.OnDataDragOver(func(_ transfer.Offer, over bool) {
		dataOver = over
		syncOver()
	})
	el.OnFileDrop(func(files []string) {
		fileOver = false
		dataOver = false
		syncOver()
		if len(files) > 0 && v.HandleDroppedFiles(files) > 0 {
			v.focusComposerInput()
		}
	})
	el.OnDataDrop(dropOpts, func(drop transfer.Drop) {
		fileOver = false
		dataOver = false
		syncOver()
		if paths, err := drop.Data.Files(); err == nil && len(paths) > 0 {
			if v.HandleDroppedFiles(paths) > 0 {
				v.focusComposerInput()
			}
		}
	})
}

// renderWorkspaceDropOverlay draws a crisp Braun dashed dropzone highlight across the chat
// workspace when files are dragged over the stream area.
func (v *View) renderWorkspaceDropOverlay(_ theme.Palette) {
	ap := theme.Adaptive()
	scrim := style.LightDark(style.RGBA(255, 250, 244, 0.84), style.RGBA(20, 22, 27, 0.84))
	cardShadow := style.LightDark(style.RGBA(15, 23, 42, 0.14), style.RGBA(0, 0, 0, 0.45))

	ui.Box().Key("chat-workspace-drop-overlay").
		Style(
			style.Position(style.Absolute),
			style.Left(14),
			style.Top(14),
			style.Right(14),
			style.Bottom(14),
			style.Radius(16),
			style.Background(scrim),
			style.BorderWidth(2),
			style.BorderColor(ap.Orange),
			style.BorderStyle(style.Dashed),
			style.Align(style.Center),
			style.Justify(style.Center),
		).
		Children(func() {
			ui.Column().
				Style(
					style.Padding(18, 26),
					style.Gap(8),
					style.Radius(14),
					style.Background(ap.CardBg),
					style.BorderWidth(1.5),
					style.BorderColor(ap.Orange),
					style.Shadow(style.BoxShadow{X: 0, Y: 10, Blur: 28, Spread: -6, Color: cardShadow}),
					style.Align(style.Center),
				).
				Children(func() {
					ui.Box().
						Style(style.Width(40), style.Height(40), style.Radius(11), style.Background(ap.OrangeSoft), style.Align(style.Center), style.Justify(style.Center)).
						Children(func() {
							svgIcon("paperclip", 20, ap.Orange)
						})
					ui.Text("释放以添加文件到当前对话").
						Style(style.FontSize(14.5), style.FontWeight(650), style.TextColor(ap.Ink), style.SingleLine(true))
					ui.Text("支持图片、代码与文档 · 单文件上限 20 MB").
						Style(style.FontSize(12), style.TextColor(ap.Muted), style.SingleLine(true))
				})
		})
}

// renderComposerDropOverlay draws a crisp Braun dashed dropzone highlight inside the composer card
// when files are dragged directly over the composer.
func (v *View) renderComposerDropOverlay(_ theme.Palette) {
	ap := theme.Adaptive()
	tint := style.LightDark(style.RGBA(255, 247, 237, 0.92), style.RGBA(34, 24, 18, 0.90))

	ui.Row().Key("chat-composer-drop-overlay").
		Style(
			style.Position(style.Absolute),
			style.Left(0),
			style.Top(0),
			style.Right(0),
			style.Bottom(0),
			style.Radius(14),
			style.Background(tint),
			style.Justify(style.Center),
			style.Align(style.Center),
			style.Gap(10),
		).
		Children(func() {
			ui.Box().
				Style(style.Width(32), style.Height(32), style.Radius(9), style.Background(ap.OrangeSoft), style.Align(style.Center), style.Justify(style.Center)).
				Children(func() {
					svgIcon("paperclip", 17, ap.Orange)
				})
			ui.Column().Style(style.Gap(2)).Children(func() {
				ui.Text("释放以添加图片或文件附件").
					Style(style.FontSize(13.5), style.FontWeight(650), style.TextColor(ap.Orange), style.SingleLine(true))
				ui.Text("支持 PNG / JPG / WebP / GIF / BMP、代码与文档（≤ 20 MB）").
					Style(style.FontSize(11), style.TextColor(ap.Muted), style.SingleLine(true))
			})
		})
}

// wireElementSessionDrop wires MyGo 1.0's typed in-window drag-and-drop (OnDragOver / OnDrop)
// for SessionDragPayload dragged from the Sidebar onto the Chat Composer.
func (v *View) wireElementSessionDrop(el ui.Element, overSig *ui.Signal[bool], payloadSig *ui.Signal[state.SessionDragPayload]) {
	if v == nil || !el.Valid() {
		return
	}
	el.OnDragOver(func(d state.SessionDragPayload, over bool) {
		if payloadSig != nil {
			if over {
				payloadSig.Set(d)
			} else {
				payloadSig.Set(state.SessionDragPayload{})
			}
		}
		if overSig != nil {
			overSig.Set(over)
		}
	})
	el.OnDrop(func(d state.SessionDragPayload, _ ui.Point) {
		if overSig != nil {
			overSig.Set(false)
		}
		if payloadSig != nil {
			payloadSig.Set(state.SessionDragPayload{})
		}
		if v.store != nil {
			v.store.SetActiveSessionDrag(nil)
		}
		v.AddSessionRef(state.ComposerSessionRef{
			Key:     d.Key,
			AgentID: d.AgentID,
			ID:      d.ID,
			Title:   d.Title,
		})
		v.focusComposerInput()
	})
}

// renderComposerSessionDropOverlay draws the Braun dashed drop highlight inside the Composer
// when a Sidebar session is dragged over it ("松开以引用会话：<title>").
func (v *View) renderComposerSessionDropOverlay(p theme.Palette, dragged state.SessionDragPayload) {
	ap := theme.Adaptive()
	tint := style.LightDark(style.RGBA(255, 247, 237, 0.93), style.RGBA(34, 24, 18, 0.91))
	title := strings.TrimSpace(dragged.Title)
	if title == "" {
		title = "未命名会话"
	}
	ui.Row().Key("chat-composer-session-drop-overlay").
		Style(
			style.Position(style.Absolute),
			style.Left(0),
			style.Top(0),
			style.Right(0),
			style.Bottom(0),
			style.Radius(14),
			style.Background(tint),
			style.Justify(style.Center),
			style.Align(style.Center),
			style.Gap(10),
		).
		Children(func() {
			ui.Box().
				Style(style.Width(32), style.Height(32), style.Radius(9), style.Background(ap.OrangeSoft), style.Align(style.Center), style.Justify(style.Center)).
				Children(func() {
					if bmp := theme.AgentBrandBitmap(dragged.AgentKind, p.Dark); bmp != nil {
						ui.Image(bmp).Fit(ui.Contain).Style(style.Width(18), style.Height(18))
					} else {
						svgIcon("chat", 17, ap.Orange)
					}
				})
			ui.Column().Style(style.Gap(2), style.MaxWidth(360)).Children(func() {
				ui.Text("松开以引用会话："+title).
					Style(style.FontSize(13.5), style.FontWeight(650), style.TextColor(ap.Orange), style.SingleLine(true), style.Ellipsis("…"))
				ui.Text("发送时将附带该会话的星序引用键，Agent 可按需读取上下文").
					Style(style.FontSize(11), style.TextColor(ap.Muted), style.SingleLine(true))
			})
		})
}
