package state

import (
	"sort"
	"strings"
	"sync"
	"time"

	"astrorder.dev/mygo/internal/api"
)

const (
	messageCacheSchemaVersion      = 1
	maxPersistedMessageSessions    = 48
	maxPersistedMessagesPerSession = 50
	maxPersistedMessageCacheBytes  = 12 * 1024 * 1024 // 12 MiB hard disk cap
	defaultMessageCacheDebounce    = 1200 * time.Millisecond
)

// CachedSessionMessages stores the most recent page of transcript messages for instant
// <2ms local hydration when switching back to a dormant/inactive session.
type CachedSessionMessages struct {
	Messages   []api.Message
	NextCursor string
	CachedAt   time.Time
}

type persistedMessageCacheFile struct {
	Version int                                `json:"version"`
	Entries map[string]persistedSessionMessage `json:"entries"`
}

type persistedSessionMessage struct {
	Messages   []api.Message `json:"messages,omitempty"`
	NextCursor string        `json:"next_cursor,omitempty"`
	CachedAt   string        `json:"cached_at,omitempty"`
}

var (
	messageCachePathMu       sync.RWMutex
	messageCachePathOverride string

	messageCacheDebounceMu sync.RWMutex
	messageCacheDebounce   = defaultMessageCacheDebounce

	messageCacheIOMu sync.Mutex
)

// SetMessageCachePathForTest overrides the persistent message cache file path for isolated tests.
func SetMessageCachePathForTest(path string) (restore func()) {
	messageCachePathMu.Lock()
	prev := messageCachePathOverride
	messageCachePathOverride = path
	messageCachePathMu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			messageCachePathMu.Lock()
			messageCachePathOverride = prev
			messageCachePathMu.Unlock()
		})
	}
}

func getMessageCachePathOverride() string {
	messageCachePathMu.RLock()
	p := messageCachePathOverride
	messageCachePathMu.RUnlock()
	return p
}

// SetMessageCacheDebounceForTest overrides the message cache save debounce interval for tests.
func SetMessageCacheDebounceForTest(d time.Duration) (restore func()) {
	messageCacheDebounceMu.Lock()
	prev := messageCacheDebounce
	messageCacheDebounce = d
	messageCacheDebounceMu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			messageCacheDebounceMu.Lock()
			messageCacheDebounce = prev
			messageCacheDebounceMu.Unlock()
		})
	}
}

func getMessageCacheDebounce() time.Duration {
	messageCacheDebounceMu.RLock()
	d := messageCacheDebounce
	messageCacheDebounceMu.RUnlock()
	return d
}

// EnableMessageCachePersistence toggles disk persistence for the client session transcript LRU cache.
// Defaults to false in NewStore() so unit tests never read or pollute user config directories.
func (s *Store) EnableMessageCachePersistence(enabled bool) {
	if s == nil {
		return
	}
	s.messageCacheEnabled.Store(enabled)
	if !enabled {
		s.msgCacheMu.Lock()
		if s.msgCacheSaveTimer != nil {
			s.msgCacheSaveTimer.Stop()
			s.msgCacheSaveTimer = nil
		}
		s.msgCacheDirty = false
		s.msgCacheMu.Unlock()
	}
}

// LoadMessageCache loads the persisted transcript LRU index from disk without inflating State.Messages
// until a session is actually selected via HydrateCachedMessages.
func (s *Store) LoadMessageCache() error {
	if s == nil || !s.messageCacheEnabled.Load() {
		return nil
	}
	messageCacheIOMu.Lock()
	loaded, found, err := loadMessageCachePlatform()
	messageCacheIOMu.Unlock()
	if err != nil || !found {
		return err
	}
	s.msgCacheMu.Lock()
	if s.diskMessageCache == nil {
		s.diskMessageCache = make(map[string]CachedSessionMessages, len(loaded))
	}
	for k, entry := range loaded {
		if k == "" || len(entry.Messages) == 0 {
			continue
		}
		if _, exists := s.diskMessageCache[k]; !exists {
			s.diskMessageCache[k] = entry
		}
	}
	pruneDiskMessageCacheLocked(s.diskMessageCache)
	s.msgCacheMu.Unlock()
	return nil
}

// HasCachedMessages reports whether a session has messages immediately available in memory or disk cache.
func (s *Store) HasCachedMessages(agentID, sessionID string) bool {
	if s == nil || agentID == "" || sessionID == "" {
		return false
	}
	key := api.ScopeKey(agentID, sessionID)
	s.mu.RLock()
	inMem := s.state.MessagesLoaded[key] || len(s.state.Messages[key]) > 0
	s.mu.RUnlock()
	if inMem {
		return true
	}
	s.msgCacheMu.Lock()
	entry, ok := s.diskMessageCache[key]
	s.msgCacheMu.Unlock()
	return ok && len(entry.Messages) > 0
}

// HydrateCachedMessages immediately populates State.Messages from the local disk transcript LRU
// cache if available, enabling <2ms instant rendering on inactive session switches while fresh
// network revalidation runs silently in the background.
func (s *Store) HydrateCachedMessages(agentID, sessionID string) bool {
	if s == nil || agentID == "" || sessionID == "" {
		return false
	}
	key := api.ScopeKey(agentID, sessionID)

	var alreadyInMem bool
	s.mu.Lock()
	if s.state.MessagesLoaded[key] || len(s.state.Messages[key]) > 0 {
		touchMessageLRULocked(&s.state, key)
		alreadyInMem = true
	}
	s.mu.Unlock()
	if alreadyInMem {
		return true
	}

	s.msgCacheMu.Lock()
	entry, ok := s.diskMessageCache[key]
	if ok {
		entry.CachedAt = s.nowFunc()
		s.diskMessageCache[key] = entry
	}
	s.msgCacheMu.Unlock()
	if !ok || len(entry.Messages) == 0 {
		return false
	}

	s.Update(func(st *State) {
		if st.MessagesLoaded[key] || len(st.Messages[key]) > 0 {
			touchMessageLRULocked(st, key)
			return
		}
		cp := make([]api.Message, len(entry.Messages))
		copy(cp, entry.Messages)
		st.Messages[key] = cp
		st.MessageNextCursor[key] = entry.NextCursor
		if st.MessagesLoading != nil {
			delete(st.MessagesLoading, key)
		}
		if st.MessagesLoaded == nil {
			st.MessagesLoaded = make(map[string]bool)
		}
		st.MessagesLoaded[key] = true
		st.ProcessSteps[key] = deriveProcessSteps(cp, st.Tasks[key])
		touchMessageLRULocked(st, key)
		evictOldMessagesLocked(st, key)
	})
	return true
}

func (s *Store) recordMessageCache(key string, msgs []api.Message, nextCursor string) {
	if s == nil || key == "" || !s.messageCacheEnabled.Load() || len(msgs) == 0 {
		return
	}
	trimmed := msgs
	if len(trimmed) > maxPersistedMessagesPerSession {
		trimmed = trimmed[len(trimmed)-maxPersistedMessagesPerSession:]
	}
	cp := make([]api.Message, len(trimmed))
	copy(cp, trimmed)

	s.msgCacheMu.Lock()
	if s.diskMessageCache == nil {
		s.diskMessageCache = make(map[string]CachedSessionMessages, 16)
	}
	s.diskMessageCache[key] = CachedSessionMessages{
		Messages:   cp,
		NextCursor: nextCursor,
		CachedAt:   s.nowFunc(),
	}
	pruneDiskMessageCacheLocked(s.diskMessageCache)
	s.msgCacheDirty = true
	if s.msgCacheSaveTimer != nil {
		s.msgCacheSaveTimer.Stop()
	}
	delay := getMessageCacheDebounce()
	s.msgCacheSaveTimer = time.AfterFunc(delay, func() {
		_ = s.FlushMessageCache()
	})
	s.msgCacheMu.Unlock()
}

// FlushMessageCache immediately writes any pending dirty session transcript cache entries to disk.
func (s *Store) FlushMessageCache() error {
	if s == nil || !s.messageCacheEnabled.Load() {
		return nil
	}
	s.msgCacheMu.Lock()
	if s.msgCacheSaveTimer != nil {
		s.msgCacheSaveTimer.Stop()
		s.msgCacheSaveTimer = nil
	}
	if !s.msgCacheDirty {
		s.msgCacheMu.Unlock()
		return nil
	}
	snap := make(map[string]CachedSessionMessages, len(s.diskMessageCache))
	for k, v := range s.diskMessageCache {
		cp := make([]api.Message, len(v.Messages))
		copy(cp, v.Messages)
		snap[k] = CachedSessionMessages{
			Messages:   cp,
			NextCursor: v.NextCursor,
			CachedAt:   v.CachedAt,
		}
	}
	s.msgCacheDirty = false
	s.msgCacheMu.Unlock()

	messageCacheIOMu.Lock()
	err := saveMessageCachePlatform(snap)
	messageCacheIOMu.Unlock()
	return err
}

func pruneDiskMessageCacheLocked(entries map[string]CachedSessionMessages) {
	if len(entries) <= maxPersistedMessageSessions {
		return
	}
	type item struct {
		key string
		at  time.Time
	}
	list := make([]item, 0, len(entries))
	for k, v := range entries {
		list = append(list, item{key: k, at: v.CachedAt})
	}
	sort.Slice(list, func(i, j int) bool {
		if !list[i].at.Equal(list[j].at) {
			return list[i].at.After(list[j].at)
		}
		return list[i].key < list[j].key
	})
	for i := maxPersistedMessageSessions; i < len(list); i++ {
		delete(entries, list[i].key)
	}
}

func encodePersistedMessageCache(entries map[string]CachedSessionMessages) persistedMessageCacheFile {
	out := persistedMessageCacheFile{
		Version: messageCacheSchemaVersion,
		Entries: make(map[string]persistedSessionMessage, len(entries)),
	}
	for k, v := range entries {
		if k == "" || len(v.Messages) == 0 {
			continue
		}
		ts := ""
		if !v.CachedAt.IsZero() {
			ts = v.CachedAt.UTC().Format(time.RFC3339Nano)
		}
		out.Entries[k] = persistedSessionMessage{
			Messages:   v.Messages,
			NextCursor: v.NextCursor,
			CachedAt:   ts,
		}
	}
	return out
}

func decodePersistedMessageCache(file persistedMessageCacheFile) map[string]CachedSessionMessages {
	out := make(map[string]CachedSessionMessages, len(file.Entries))
	for k, v := range file.Entries {
		if strings.TrimSpace(k) == "" || len(v.Messages) == 0 {
			continue
		}
		var ts time.Time
		if v.CachedAt != "" {
			ts, _ = time.Parse(time.RFC3339Nano, v.CachedAt)
		}
		msgs := v.Messages
		if len(msgs) > maxPersistedMessagesPerSession {
			msgs = msgs[len(msgs)-maxPersistedMessagesPerSession:]
		}
		out[k] = CachedSessionMessages{
			Messages:   msgs,
			NextCursor: v.NextCursor,
			CachedAt:   ts,
		}
	}
	return out
}
