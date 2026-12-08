package settingsapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"astrorder.dev/app-server/internal/store"
)

const (
	todosBasePath = "/api/v1/todos"
	prefTodosKey  = "office:todos"
	maxTodosCount = 500
)

var (
	todosMu                  sync.Mutex
	ErrTodoNotFound          = errors.New("未找到对应待办")
	ErrTodoTextEmpty         = errors.New("待办内容不能为空")
	ErrTodoInvalidReminderAt = errors.New("reminder_at 必须为合法的 RFC3339 时间格式")
	ErrTodoInvalidRecurrence = errors.New("recurrence 格式无效（支持 daily / weekdays / weekly[:mon..sun] / monthly[:1..31]）")
)

// OfficeTodoItem represents a personal/office task managed inside the unified Action Inbox.
type OfficeTodoItem struct {
	ID               string `json:"id"`
	Text             string `json:"text"`
	Status           string `json:"status"`   // "open" | "done"
	Priority         string `json:"priority"` // "high" | "medium" | "low"
	DueDate          string `json:"due_date,omitempty"`
	Owner            string `json:"owner,omitempty"`
	ProjectKey       string `json:"project_key,omitempty"`
	Note             string `json:"note,omitempty"`
	LinkedSessionKey string `json:"linked_session_key,omitempty"`
	SourcePath       string `json:"source_path,omitempty"`
	ReminderAt       string `json:"reminder_at,omitempty"`
	ReminderChannel  string `json:"reminder_channel,omitempty"`
	ReminderTarget   string `json:"reminder_target,omitempty"`
	ReminderSentAt   string `json:"reminder_sent_at,omitempty"`
	Recurrence       string `json:"recurrence,omitempty"`
	LastDecision     string `json:"last_decision,omitempty"`
	LastDecisionNote string `json:"last_decision_note,omitempty"`
	LastDecisionAt   string `json:"last_decision_at,omitempty"`
	CreatedAt        string `json:"created_at,omitempty"`
	UpdatedAt        string `json:"updated_at,omitempty"`
}

// OfficeTodoPatch describes partial updates to an existing OfficeTodoItem.
// A nil field leaves the existing value unchanged; an empty string clears optional fields.
type OfficeTodoPatch struct {
	Text             *string
	Status           *string
	Priority         *string
	DueDate          *string
	Owner            *string
	ProjectKey       *string
	Note             *string
	LinkedSessionKey *string
	SourcePath       *string
	ReminderAt       *string
	ReminderChannel  *string
	ReminderTarget   *string
	Recurrence       *string
}

func randomTodoID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "todo_" + hex.EncodeToString(b[:])
}

func normalizeTodoStatus(raw string) string {
	if strings.EqualFold(strings.TrimSpace(raw), "done") {
		return "done"
	}
	return "open"
}

func normalizeTodoPriority(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "high", "高", "p0", "p1":
		return "high"
	case "low", "低", "p3":
		return "low"
	default:
		return "medium"
	}
}

func matchesTodos(method, path string) bool {
	clean := strings.TrimRight(path, "/")
	if clean == todosBasePath {
		return method == http.MethodGet || method == http.MethodPost
	}
	if clean == todosBasePath+"/feedback" {
		return method == http.MethodGet
	}
	if strings.HasPrefix(clean, todosBasePath+"/") {
		rest := strings.TrimPrefix(clean, todosBasePath+"/")
		if rest != "" && !strings.Contains(rest, "/") {
			return method == http.MethodPatch || method == http.MethodDelete
		}
		if strings.HasSuffix(rest, "/feedback") {
			id := strings.TrimSuffix(rest, "/feedback")
			if id != "" && !strings.Contains(id, "/") {
				return method == http.MethodPost
			}
		}
	}
	return false
}

func (h *handler) serveTodos(w http.ResponseWriter, r *http.Request) {
	clean := strings.TrimRight(r.URL.Path, "/")
	if clean == todosBasePath {
		if r.Method == http.MethodGet {
			h.handleListTodos(w, r)
		} else {
			h.handleCreateTodo(w, r)
		}
		return
	}
	if clean == todosBasePath+"/feedback" && r.Method == http.MethodGet {
		h.handleListTodoFeedbacks(w, r)
		return
	}
	if strings.HasPrefix(clean, todosBasePath+"/") {
		rest := strings.TrimPrefix(clean, todosBasePath+"/")
		if strings.HasSuffix(rest, "/feedback") && r.Method == http.MethodPost {
			id := strings.TrimSuffix(rest, "/feedback")
			if id != "" && !strings.Contains(id, "/") {
				h.handleSubmitTodoFeedback(w, r, id)
				return
			}
		}
		if !strings.Contains(rest, "/") {
			if r.Method == http.MethodPatch {
				h.handlePatchTodo(w, r, rest)
				return
			}
			if r.Method == http.MethodDelete {
				h.handleDeleteTodo(w, r, rest)
				return
			}
		}
	}
	fail(w, http.StatusNotFound, "Not Found")
}

func loadTodosFromStore(ctx context.Context, st *store.Store) ([]OfficeTodoItem, error) {
	if st == nil {
		return []OfficeTodoItem{}, nil
	}
	pref, err := st.GetPreference(ctx, prefTodosKey)
	if err != nil {
		return nil, err
	}
	if !pref.Exists || pref.Value == nil {
		return []OfficeTodoItem{}, nil
	}
	raw, err := json.Marshal(pref.Value)
	if err != nil {
		return []OfficeTodoItem{}, nil
	}
	var list []OfficeTodoItem
	if err := json.Unmarshal(raw, &list); err != nil {
		return []OfficeTodoItem{}, nil
	}
	for i := range list {
		list[i].Status = normalizeTodoStatus(list[i].Status)
		list[i].Priority = normalizeTodoPriority(list[i].Priority)
	}
	sortTodos(list)
	return list, nil
}

func saveTodosToStore(ctx context.Context, st *store.Store, list []OfficeTodoItem) error {
	if st == nil {
		return errors.New("store unavailable")
	}
	sortTodos(list)
	if len(list) > maxTodosCount {
		list = list[:maxTodosCount]
	}
	return st.SetPreference(ctx, prefTodosKey, list, true)
}

// ListTodos safely reads all personal/office todo items along with the open count.
func ListTodos(ctx context.Context, st *store.Store) ([]OfficeTodoItem, int, error) {
	todosMu.Lock()
	defer todosMu.Unlock()
	list, err := loadTodosFromStore(ctx, st)
	if err != nil {
		return nil, 0, err
	}
	openCount := 0
	for _, it := range list {
		if it.Status == "open" {
			openCount++
		}
	}
	return list, openCount, nil
}

// CreateTodo safely appends a new personal/office todo item into the shared
// Action Inbox preference store under the package mutex.
func CreateTodo(ctx context.Context, st *store.Store, input OfficeTodoItem) (OfficeTodoItem, error) {
	text := strings.TrimSpace(input.Text)
	if text == "" {
		return OfficeTodoItem{}, ErrTodoTextEmpty
	}
	reminderAt, err := NormalizeTodoReminderAt(input.ReminderAt)
	if err != nil {
		return OfficeTodoItem{}, err
	}
	recurrence, err := NormalizeTodoRecurrence(input.Recurrence)
	if err != nil {
		return OfficeTodoItem{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	item := OfficeTodoItem{
		ID:               randomTodoID(),
		Text:             text,
		Status:           "open",
		Priority:         normalizeTodoPriority(input.Priority),
		DueDate:          strings.TrimSpace(input.DueDate),
		Owner:            strings.TrimSpace(input.Owner),
		ProjectKey:       strings.TrimSpace(input.ProjectKey),
		Note:             strings.TrimSpace(input.Note),
		LinkedSessionKey: strings.TrimSpace(input.LinkedSessionKey),
		SourcePath:       strings.TrimSpace(input.SourcePath),
		ReminderAt:       reminderAt,
		ReminderChannel:  strings.TrimSpace(input.ReminderChannel),
		ReminderTarget:   strings.TrimSpace(input.ReminderTarget),
		Recurrence:       recurrence,
		CreatedAt:        now,
		UpdatedAt:        now,
	}

	todosMu.Lock()
	defer todosMu.Unlock()
	list, err := loadTodosFromStore(ctx, st)
	if err != nil {
		return OfficeTodoItem{}, err
	}
	list = append([]OfficeTodoItem{item}, list...)
	if err := saveTodosToStore(ctx, st, list); err != nil {
		return OfficeTodoItem{}, err
	}
	return item, nil
}

// UpdateTodo safely applies a partial patch to an existing todo item under todosMu.
func UpdateTodo(ctx context.Context, st *store.Store, id string, patch OfficeTodoPatch) (OfficeTodoItem, error) {
	updated, _, err := UpdateTodoWithResult(ctx, st, id, patch)
	return updated, err
}

// UpdateTodoWithResult safely applies a partial patch to an existing todo item under todosMu.
// When an open recurring todo is marked "done", it atomically creates and returns nextItem
// for the next recurrence cycle.
func UpdateTodoWithResult(ctx context.Context, st *store.Store, id string, patch OfficeTodoPatch) (OfficeTodoItem, *OfficeTodoItem, error) {
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return OfficeTodoItem{}, nil, ErrTodoNotFound
	}
	var normReminderAt string
	if patch.ReminderAt != nil {
		var err error
		normReminderAt, err = NormalizeTodoReminderAt(*patch.ReminderAt)
		if err != nil {
			return OfficeTodoItem{}, nil, err
		}
	}
	var normRecurrence string
	if patch.Recurrence != nil {
		var err error
		normRecurrence, err = NormalizeTodoRecurrence(*patch.Recurrence)
		if err != nil {
			return OfficeTodoItem{}, nil, err
		}
	}

	todosMu.Lock()
	defer todosMu.Unlock()
	list, err := loadTodosFromStore(ctx, st)
	if err != nil {
		return OfficeTodoItem{}, nil, err
	}
	nowTime := time.Now()
	now := nowTime.UTC().Format(time.RFC3339)
	for i := range list {
		if list[i].ID != cleanID {
			continue
		}
		prevStatus := list[i].Status
		prevReminderAt := list[i].ReminderAt
		if patch.Text != nil && strings.TrimSpace(*patch.Text) != "" {
			list[i].Text = strings.TrimSpace(*patch.Text)
		}
		if patch.Status != nil {
			list[i].Status = normalizeTodoStatus(*patch.Status)
		}
		if patch.Priority != nil {
			list[i].Priority = normalizeTodoPriority(*patch.Priority)
		}
		if patch.DueDate != nil {
			list[i].DueDate = strings.TrimSpace(*patch.DueDate)
		}
		if patch.Owner != nil {
			list[i].Owner = strings.TrimSpace(*patch.Owner)
		}
		if patch.ProjectKey != nil {
			list[i].ProjectKey = strings.TrimSpace(*patch.ProjectKey)
		}
		if patch.Note != nil {
			list[i].Note = strings.TrimSpace(*patch.Note)
		}
		if patch.LinkedSessionKey != nil {
			list[i].LinkedSessionKey = strings.TrimSpace(*patch.LinkedSessionKey)
		}
		if patch.SourcePath != nil {
			list[i].SourcePath = strings.TrimSpace(*patch.SourcePath)
		}
		if patch.ReminderAt != nil {
			list[i].ReminderAt = normReminderAt
			if normReminderAt == "" || normReminderAt != prevReminderAt {
				list[i].ReminderSentAt = ""
			}
		}
		if patch.ReminderChannel != nil {
			list[i].ReminderChannel = strings.TrimSpace(*patch.ReminderChannel)
		}
		if patch.ReminderTarget != nil {
			list[i].ReminderTarget = strings.TrimSpace(*patch.ReminderTarget)
		}
		if patch.Recurrence != nil {
			list[i].Recurrence = normRecurrence
		}
		list[i].UpdatedAt = now
		updated := list[i]

		var nextItem *OfficeTodoItem
		if prevStatus != "done" && updated.Status == "done" && updated.Recurrence != "" {
			baseDate := strings.TrimSpace(updated.DueDate)
			if baseDate == "" {
				baseDate = nowTime.Format("2006-01-02")
			}
			nextDue := ComputeNextRecurrenceDate(baseDate, updated.Recurrence, nowTime)
			nextReminder := AdvanceReminderAt(updated.ReminderAt, baseDate, nextDue)
			spawned := OfficeTodoItem{
				ID:               randomTodoID(),
				Text:             updated.Text,
				Status:           "open",
				Priority:         updated.Priority,
				DueDate:          nextDue,
				Owner:            updated.Owner,
				ProjectKey:       updated.ProjectKey,
				Note:             updated.Note,
				LinkedSessionKey: updated.LinkedSessionKey,
				SourcePath:       updated.SourcePath,
				ReminderAt:       nextReminder,
				ReminderChannel:  updated.ReminderChannel,
				ReminderTarget:   updated.ReminderTarget,
				Recurrence:       updated.Recurrence,
				CreatedAt:        now,
				UpdatedAt:        now,
			}
			list = append([]OfficeTodoItem{spawned}, list...)
			nextItem = &spawned
		}

		if err := saveTodosToStore(ctx, st, list); err != nil {
			return OfficeTodoItem{}, nil, err
		}
		return updated, nextItem, nil
	}
	return OfficeTodoItem{}, nil, ErrTodoNotFound
}

// DeleteTodo safely removes a todo item by ID under todosMu.
func DeleteTodo(ctx context.Context, st *store.Store, id string) error {
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return ErrTodoNotFound
	}
	todosMu.Lock()
	defer todosMu.Unlock()
	list, err := loadTodosFromStore(ctx, st)
	if err != nil {
		return err
	}
	next := make([]OfficeTodoItem, 0, len(list))
	found := false
	for _, it := range list {
		if it.ID == cleanID {
			found = true
			continue
		}
		next = append(next, it)
	}
	if !found {
		return ErrTodoNotFound
	}
	return saveTodosToStore(ctx, st, next)
}

func sortTodos(list []OfficeTodoItem) {
	priorityRank := map[string]int{"high": 0, "medium": 1, "low": 2}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].Status != list[j].Status {
			return list[i].Status == "open"
		}
		if list[i].DueDate != list[j].DueDate {
			if list[i].DueDate == "" {
				return false
			}
			if list[j].DueDate == "" {
				return true
			}
			return list[i].DueDate < list[j].DueDate
		}
		if priorityRank[list[i].Priority] != priorityRank[list[j].Priority] {
			return priorityRank[list[i].Priority] < priorityRank[list[j].Priority]
		}
		return list[i].UpdatedAt > list[j].UpdatedAt
	})
}

func (h *handler) handleListTodos(w http.ResponseWriter, r *http.Request) {
	list, openCount, err := ListTodos(r.Context(), h.Store)
	if err != nil {
		fail(w, http.StatusInternalServerError, "读取待办列表失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items":      list,
		"open_count": openCount,
	})
}

func (h *handler) handleCreateTodo(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Text             string `json:"text"`
		Priority         string `json:"priority"`
		DueDate          string `json:"due_date"`
		Owner            string `json:"owner"`
		ProjectKey       string `json:"project_key"`
		Note             string `json:"note"`
		LinkedSessionKey string `json:"linked_session_key"`
		SourcePath       string `json:"source_path"`
		ReminderAt       string `json:"reminder_at"`
		ReminderChannel  string `json:"reminder_channel"`
		ReminderTarget   string `json:"reminder_target"`
		Recurrence       string `json:"recurrence"`
	}
	if err := decode(r, &req); err != nil {
		fail(w, http.StatusUnprocessableEntity, "Invalid request")
		return
	}
	item, err := CreateTodo(r.Context(), h.Store, OfficeTodoItem{
		Text:             req.Text,
		Priority:         req.Priority,
		DueDate:          req.DueDate,
		Owner:            req.Owner,
		ProjectKey:       req.ProjectKey,
		Note:             req.Note,
		LinkedSessionKey: req.LinkedSessionKey,
		SourcePath:       req.SourcePath,
		ReminderAt:       req.ReminderAt,
		ReminderChannel:  req.ReminderChannel,
		ReminderTarget:   req.ReminderTarget,
		Recurrence:       req.Recurrence,
	})
	if err != nil {
		if errors.Is(err, ErrTodoTextEmpty) || errors.Is(err, ErrTodoInvalidReminderAt) || errors.Is(err, ErrTodoInvalidRecurrence) {
			fail(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
		fail(w, http.StatusInternalServerError, "保存待办失败")
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (h *handler) handlePatchTodo(w http.ResponseWriter, r *http.Request, id string) {
	var req struct {
		Text             *string `json:"text"`
		Status           *string `json:"status"`
		Priority         *string `json:"priority"`
		DueDate          *string `json:"due_date"`
		Owner            *string `json:"owner"`
		ProjectKey       *string `json:"project_key"`
		Note             *string `json:"note"`
		LinkedSessionKey *string `json:"linked_session_key"`
		SourcePath       *string `json:"source_path"`
		ReminderAt       *string `json:"reminder_at"`
		ReminderChannel  *string `json:"reminder_channel"`
		ReminderTarget   *string `json:"reminder_target"`
		Recurrence       *string `json:"recurrence"`
	}
	if err := decode(r, &req); err != nil {
		fail(w, http.StatusUnprocessableEntity, "Invalid request")
		return
	}
	updated, nextItem, err := UpdateTodoWithResult(r.Context(), h.Store, id, OfficeTodoPatch{
		Text:             req.Text,
		Status:           req.Status,
		Priority:         req.Priority,
		DueDate:          req.DueDate,
		Owner:            req.Owner,
		ProjectKey:       req.ProjectKey,
		Note:             req.Note,
		LinkedSessionKey: req.LinkedSessionKey,
		SourcePath:       req.SourcePath,
		ReminderAt:       req.ReminderAt,
		ReminderChannel:  req.ReminderChannel,
		ReminderTarget:   req.ReminderTarget,
		Recurrence:       req.Recurrence,
	})
	if err != nil {
		if errors.Is(err, ErrTodoNotFound) {
			fail(w, http.StatusNotFound, ErrTodoNotFound.Error())
			return
		}
		if errors.Is(err, ErrTodoInvalidReminderAt) || errors.Is(err, ErrTodoInvalidRecurrence) {
			fail(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
		fail(w, http.StatusInternalServerError, "更新待办失败")
		return
	}
	if nextItem != nil {
		writeJSON(w, http.StatusOK, struct {
			OfficeTodoItem
			NextItem *OfficeTodoItem `json:"next_item,omitempty"`
		}{
			OfficeTodoItem: updated,
			NextItem:       nextItem,
		})
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *handler) handleDeleteTodo(w http.ResponseWriter, r *http.Request, id string) {
	if err := DeleteTodo(r.Context(), h.Store, id); err != nil {
		if errors.Is(err, ErrTodoNotFound) {
			fail(w, http.StatusNotFound, ErrTodoNotFound.Error())
			return
		}
		fail(w, http.StatusInternalServerError, "删除待办失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id})
}
