package settingsapi

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/store"
)

const defaultTodoReminderInterval = 15 * time.Second

// TodoEventPublisher publishes live UI / notification events for due todos.
type TodoEventPublisher interface {
	Publish(ctx context.Context, eventType string, data map[string]any) error
}

// TodoIMSendFunc sends a plain text reminder through im-bridge (WeChat/DingTalk/Telegram).
type TodoIMSendFunc func(ctx context.Context, channel, target, text string) error

// TodoReminderOptions configures the background personal-todo reminder poller.
type TodoReminderOptions struct {
	Store         *store.Store
	EventPub      TodoEventPublisher
	SendIM        TodoIMSendFunc
	ExtraDueItems func(ctx context.Context, now time.Time) []OfficeTodoItem
	Interval      time.Duration
	Now           func() time.Time
	Logger        *slog.Logger
}

// NormalizeTodoReminderAt validates an optional RFC3339 reminder timestamp.
func NormalizeTodoReminderAt(raw string) (string, error) {
	clean := strings.TrimSpace(raw)
	if clean == "" {
		return "", nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, clean)
	if err != nil {
		parsed, err = time.Parse(time.RFC3339, clean)
		if err != nil {
			return "", ErrTodoInvalidReminderAt
		}
	}
	return parsed.Format(time.RFC3339), nil
}

var weekdayAliasToOrder = map[string]int{
	"mon": 1, "monday": 1, "1": 1, "周一": 1, "星期一": 1,
	"tue": 2, "tues": 2, "tuesday": 2, "2": 2, "周二": 2, "星期二": 2,
	"wed": 3, "wednesday": 3, "3": 3, "周三": 3, "星期三": 3,
	"thu": 4, "thur": 4, "thurs": 4, "thursday": 4, "4": 4, "周四": 4, "星期四": 4,
	"fri": 5, "friday": 5, "5": 5, "周五": 5, "星期五": 5,
	"sat": 6, "saturday": 6, "6": 6, "周六": 6, "星期六": 6,
	"sun": 7, "sunday": 7, "0": 7, "7": 7, "周日": 7, "周天": 7, "星期日": 7, "星期天": 7,
}

var orderToWeekdayToken = map[int]string{
	1: "mon", 2: "tue", 3: "wed", 4: "thu", 5: "fri", 6: "sat", 7: "sun",
}

func weekdayOrder(w time.Weekday) int {
	if w == time.Sunday {
		return 7
	}
	return int(w)
}

// NormalizeTodoRecurrence validates and canonicalizes recurrence rules such as
// "daily", "weekdays", "weekly", "weekly:mon", "weekly:mon,wed,fri", "monthly", or "monthly:15".
func NormalizeTodoRecurrence(raw string) (string, error) {
	clean := strings.ToLower(strings.TrimSpace(raw))
	if clean == "" {
		return "", nil
	}
	switch clean {
	case "daily", "everyday", "every_day", "每天":
		return "daily", nil
	case "weekdays", "workdays", "mon-fri", "工作日":
		return "weekdays", nil
	case "weekly", "每周":
		return "weekly", nil
	case "monthly", "每月":
		return "monthly", nil
	}
	if strings.HasPrefix(clean, "weekly:") {
		spec := strings.TrimSpace(strings.TrimPrefix(clean, "weekly:"))
		if spec == "" {
			return "", ErrTodoInvalidRecurrence
		}
		seen := map[int]bool{}
		var orders []int
		for _, tok := range strings.Split(spec, ",") {
			tok = strings.TrimSpace(tok)
			if tok == "" {
				continue
			}
			ord, ok := weekdayAliasToOrder[tok]
			if !ok {
				return "", ErrTodoInvalidRecurrence
			}
			if !seen[ord] {
				seen[ord] = true
				orders = append(orders, ord)
			}
		}
		if len(orders) == 0 {
			return "", ErrTodoInvalidRecurrence
		}
		sort.Ints(orders)
		names := make([]string, len(orders))
		for i, ord := range orders {
			names[i] = orderToWeekdayToken[ord]
		}
		return "weekly:" + strings.Join(names, ","), nil
	}
	if strings.HasPrefix(clean, "monthly:") {
		spec := strings.TrimSpace(strings.TrimPrefix(clean, "monthly:"))
		day, err := strconv.Atoi(spec)
		if err != nil || day < 1 || day > 31 {
			return "", ErrTodoInvalidRecurrence
		}
		return fmt.Sprintf("monthly:%d", day), nil
	}
	return "", ErrTodoInvalidRecurrence
}

func daysInMonth(year int, month time.Month) int {
	return time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

// ComputeNextRecurrenceDate returns the next YYYY-MM-DD due date strictly after baseDateStr.
func ComputeNextRecurrenceDate(baseDateStr, recurrence string, now time.Time) string {
	normRec, err := NormalizeTodoRecurrence(recurrence)
	if err != nil || normRec == "" {
		return ""
	}
	base, err := time.Parse("2006-01-02", strings.TrimSpace(baseDateStr))
	if err != nil {
		base = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	}
	switch {
	case normRec == "daily":
		return base.AddDate(0, 0, 1).Format("2006-01-02")
	case normRec == "weekdays":
		next := base.AddDate(0, 0, 1)
		for next.Weekday() == time.Saturday || next.Weekday() == time.Sunday {
			next = next.AddDate(0, 0, 1)
		}
		return next.Format("2006-01-02")
	case normRec == "weekly":
		return base.AddDate(0, 0, 7).Format("2006-01-02")
	case strings.HasPrefix(normRec, "weekly:"):
		allowed := map[int]bool{}
		for _, tok := range strings.Split(strings.TrimPrefix(normRec, "weekly:"), ",") {
			if ord, ok := weekdayAliasToOrder[tok]; ok {
				allowed[ord] = true
			}
		}
		for offset := 1; offset <= 7; offset++ {
			cand := base.AddDate(0, 0, offset)
			if allowed[weekdayOrder(cand.Weekday())] {
				return cand.Format("2006-01-02")
			}
		}
		return base.AddDate(0, 0, 7).Format("2006-01-02")
	case normRec == "monthly":
		year, month := base.Year(), base.Month()+1
		if month > time.December {
			year++
			month = time.January
		}
		day := base.Day()
		if maxDay := daysInMonth(year, month); day > maxDay {
			day = maxDay
		}
		return time.Date(year, month, day, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
	case strings.HasPrefix(normRec, "monthly:"):
		targetDay, _ := strconv.Atoi(strings.TrimPrefix(normRec, "monthly:"))
		year, month := base.Year(), base.Month()
		if base.Day() >= targetDay {
			month++
			if month > time.December {
				year++
				month = time.January
			}
		}
		day := targetDay
		if maxDay := daysInMonth(year, month); day > maxDay {
			day = maxDay
		}
		return time.Date(year, month, day, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
	default:
		return base.AddDate(0, 0, 1).Format("2006-01-02")
	}
}

// AdvanceReminderAt shifts an RFC3339 reminder timestamp forward by the exact day
// difference between prevBaseDate and nextDueDate while preserving time-of-day and offset.
func AdvanceReminderAt(reminderAt, prevBaseDate, nextDueDate string) string {
	clean := strings.TrimSpace(reminderAt)
	if clean == "" || nextDueDate == "" {
		return ""
	}
	parsed, err := time.Parse(time.RFC3339Nano, clean)
	if err != nil {
		parsed, err = time.Parse(time.RFC3339, clean)
		if err != nil {
			return ""
		}
	}
	prevD, err1 := time.Parse("2006-01-02", strings.TrimSpace(prevBaseDate))
	nextD, err2 := time.Parse("2006-01-02", strings.TrimSpace(nextDueDate))
	if err1 != nil || err2 != nil {
		return ""
	}
	deltaDays := int(nextD.Sub(prevD).Hours() / 24)
	if deltaDays < 1 {
		deltaDays = 1
	}
	return parsed.AddDate(0, 0, deltaDays).Format(time.RFC3339)
}

func formatTodoReminderIMText(item OfficeTodoItem) string {
	lines := []string{
		"⏰ 【星序待办到期提醒】",
		"事项：" + item.Text,
	}
	if item.Priority != "" {
		prioLabel := "中"
		switch item.Priority {
		case "high":
			prioLabel = "高"
		case "low":
			prioLabel = "低"
		}
		lines = append(lines, "优先级："+prioLabel)
	}
	if item.DueDate != "" {
		lines = append(lines, "截止日期："+item.DueDate)
	}
	if item.ProjectKey != "" {
		lines = append(lines, "关联项目："+item.ProjectKey)
	}
	if item.Recurrence != "" {
		lines = append(lines, "重复周期："+item.Recurrence)
	}
	if item.SourcePath != "" {
		lines = append(lines, "关联文档："+item.SourcePath)
	}
	if item.Note != "" {
		noteRunes := []rune(item.Note)
		if len(noteRunes) > 300 {
			lines = append(lines, "备注："+string(noteRunes[:300])+"…")
		} else {
			lines = append(lines, "备注："+item.Note)
		}
	}
	return strings.Join(lines, "\n")
}

// ProcessDueTodoReminders atomically claims due open personal todos whose reminder_at
// has elapsed and has not yet fired (reminder_sent_at == ""), persists the dedup marker,
// then dispatches in-app notification + optional IM Bridge text reminders.
func ProcessDueTodoReminders(ctx context.Context, opts TodoReminderOptions) int {
	if opts.Store == nil {
		return 0
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	now := nowFn()
	nowRFC3339 := now.UTC().Format(time.RFC3339)

	var dueItems []OfficeTodoItem
	todosMu.Lock()
	list, err := loadTodosFromStore(ctx, opts.Store)
	if err == nil {
		changed := false
		for i := range list {
			it := &list[i]
			if it.Status != "open" || strings.TrimSpace(it.ReminderAt) == "" || strings.TrimSpace(it.ReminderSentAt) != "" {
				continue
			}
			remindAt, parseErr := time.Parse(time.RFC3339Nano, strings.TrimSpace(it.ReminderAt))
			if parseErr != nil {
				remindAt, parseErr = time.Parse(time.RFC3339, strings.TrimSpace(it.ReminderAt))
				if parseErr != nil {
					continue
				}
			}
			if !now.Before(remindAt) {
				it.ReminderSentAt = nowRFC3339
				it.UpdatedAt = nowRFC3339
				dueItems = append(dueItems, *it)
				changed = true
			}
		}
		if changed {
			if saveErr := saveTodosToStore(ctx, opts.Store, list); saveErr != nil {
				dueItems = nil
				if opts.Logger != nil {
					opts.Logger.Warn("todo reminder: failed to persist dedup marker", "error", saveErr)
				}
			}
		}
	}
	todosMu.Unlock()

	if opts.ExtraDueItems != nil {
		if extra := opts.ExtraDueItems(ctx, now); len(extra) > 0 {
			dueItems = append(dueItems, extra...)
		}
	}

	if len(dueItems) == 0 {
		return 0
	}

	for _, item := range dueItems {
		targetPath := "/inbox"
		noticeAgent := "todo-reminder"
		noticeSession := item.ID
		if parts := strings.SplitN(strings.TrimSpace(item.LinkedSessionKey), "::", 2); len(parts) == 2 && strings.TrimSpace(parts[0]) != "" && strings.TrimSpace(parts[1]) != "" {
			noticeAgent = strings.TrimSpace(parts[0])
			noticeSession = strings.TrimSpace(parts[1])
			targetPath = fmt.Sprintf("/chat/%s?agent_id=%s", noticeSession, noticeAgent)
		}
		if opts.EventPub != nil {
			_ = opts.EventPub.Publish(ctx, "notification.created", map[string]any{
				"key":             "todo-reminder:" + item.ID + ":" + item.ReminderAt,
				"kind":            "todo_reminder",
				"title":           "待办到期提醒",
				"message":         item.Text,
				"agent_id":        noticeAgent,
				"session_id":      noticeSession,
				"target_path":     targetPath,
				"skip_im_forward": true,
				"created_at":      nowRFC3339,
			})
			_ = opts.EventPub.Publish(ctx, "todos.changed", map[string]any{
				"todo_id": item.ID,
				"action":  "reminder_fired",
				"source":  "todo_reminder",
			})
		}
		if opts.SendIM != nil && !strings.EqualFold(strings.TrimSpace(item.ReminderChannel), "none") {
			if imErr := opts.SendIM(ctx, strings.TrimSpace(item.ReminderChannel), strings.TrimSpace(item.ReminderTarget), formatTodoReminderIMText(item)); imErr != nil && opts.Logger != nil {
				opts.Logger.Warn("todo reminder: im-bridge push failed", "todo_id", item.ID, "error", imErr)
			}
		}
	}

	return len(dueItems)
}

// StartTodoReminderLoop runs a lightweight background poller for personal todo reminders
// until ctx is cancelled.
func StartTodoReminderLoop(ctx context.Context, opts TodoReminderOptions) {
	if opts.Store == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	interval := opts.Interval
	if interval <= 0 {
		interval = defaultTodoReminderInterval
	}
	go func() {
		// Brief startup check so overdue reminders fire promptly after server restart.
		ProcessDueTodoReminders(ctx, opts)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				ProcessDueTodoReminders(ctx, opts)
			}
		}
	}()
}
