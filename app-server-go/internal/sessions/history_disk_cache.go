package sessions

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const (
	historyDiskCacheMagic      = "ASTRORDER_HC_V1"
	historyDiskCacheMaxBytes   = 2 * 1024 * 1024
	historyDiskCacheMaxFiles   = 512
	historyDiskCacheMaxAge     = 7 * 24 * time.Hour
	historyDiskCachePruneEvery = 64
)

var historyDiskCacheWrites atomic.Uint64

func (h *Handler) historyDiskCacheDir() string {
	if h == nil || h.store == nil {
		return ""
	}
	dbPath := strings.TrimSpace(h.store.Path())
	if dbPath == "" || dbPath == ":memory:" || strings.HasPrefix(dbPath, "file::memory:") {
		return ""
	}
	return filepath.Join(filepath.Dir(dbPath), "history-cache")
}

func historyDiskSessionPrefix(aid, sid string) string {
	sum := sha256.Sum256([]byte(aid + "\x00" + sid))
	return hex.EncodeToString(sum[:8])
}

func historyDiskCacheFilename(aid, sid, cacheKey string) string {
	keySum := sha256.Sum256([]byte(cacheKey))
	return historyDiskSessionPrefix(aid, sid) + "_" + hex.EncodeToString(keySum[:8]) + ".hcache"
}

func encodeHistoryDiskEnvelope(versionKey, etag string, savedAt time.Time, raw []byte) []byte {
	escapedVersion := hex.EncodeToString([]byte(versionKey))
	header := fmt.Sprintf("%s\t%d\t%s\t%s\n", historyDiskCacheMagic, savedAt.Unix(), etag, escapedVersion)
	buf := make([]byte, 0, len(header)+len(raw))
	buf = append(buf, header...)
	buf = append(buf, raw...)
	return buf
}

func decodeHistoryDiskEnvelope(data []byte) (versionKey, etag string, savedAt time.Time, raw []byte, ok bool) {
	nl := bytes.IndexByte(data, '\n')
	if nl <= 0 || nl >= len(data)-1 {
		return "", "", time.Time{}, nil, false
	}
	parts := strings.Split(string(data[:nl]), "\t")
	if len(parts) != 4 || parts[0] != historyDiskCacheMagic {
		return "", "", time.Time{}, nil, false
	}
	sec, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return "", "", time.Time{}, nil, false
	}
	verBytes, err := hex.DecodeString(parts[3])
	if err != nil {
		return "", "", time.Time{}, nil, false
	}
	rawBody := bytes.Clone(data[nl+1:])
	if len(rawBody) == 0 {
		return "", "", time.Time{}, nil, false
	}
	return string(verBytes), parts[2], time.Unix(sec, 0), rawBody, true
}

func (h *Handler) loadHistoryDiskCache(aid, sid, cacheKey string, freshTTL time.Duration) (cachedHistoryPage, bool) {
	dir := h.historyDiskCacheDir()
	if dir == "" {
		return cachedHistoryPage{}, false
	}
	fullPath := filepath.Join(dir, historyDiskCacheFilename(aid, sid, cacheKey))
	data, err := os.ReadFile(fullPath)
	if err != nil || len(data) == 0 {
		return cachedHistoryPage{}, false
	}
	versionKey, etag, savedAt, raw, ok := decodeHistoryDiskEnvelope(data)
	if !ok {
		_ = os.Remove(fullPath)
		return cachedHistoryPage{}, false
	}
	if time.Since(savedAt) > historyDiskCacheMaxAge {
		_ = os.Remove(fullPath)
		return cachedHistoryPage{}, false
	}
	if freshTTL <= 0 {
		freshTTL = historyCacheRemoteFreshTTL
	}
	return cachedHistoryPage{
		sessionKey: aid + "\x00" + sid,
		versionKey: versionKey,
		raw:        raw,
		etag:       etag,
		storedAt:   savedAt,
		freshUntil: savedAt.Add(freshTTL),
		staleUntil: savedAt.Add(historyDiskCacheMaxAge),
	}, true
}

func (h *Handler) saveHistoryDiskCacheAsync(aid, sid, cacheKey, versionKey, etag string, raw []byte) {
	dir := h.historyDiskCacheDir()
	if dir == "" || len(raw) == 0 || len(raw) > historyDiskCacheMaxBytes {
		return
	}
	payload := encodeHistoryDiskEnvelope(versionKey, etag, time.Now(), raw)
	target := filepath.Join(dir, historyDiskCacheFilename(aid, sid, cacheKey))
	shouldPrune := historyDiskCacheWrites.Add(1)%historyDiskCachePruneEvery == 0

	go func() {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return
		}
		tmpFile, err := os.CreateTemp(dir, ".hc-*.tmp")
		if err != nil {
			return
		}
		tmpPath := tmpFile.Name()
		_, wErr := tmpFile.Write(payload)
		cErr := tmpFile.Close()
		if wErr != nil || cErr != nil {
			_ = os.Remove(tmpPath)
			return
		}
		if err := os.Rename(tmpPath, target); err != nil {
			_ = os.Remove(tmpPath)
			return
		}
		if shouldPrune {
			pruneHistoryDiskCacheDir(dir)
		}
	}()
}

func (h *Handler) removeHistoryDiskCache(aid, sid string) {
	dir := h.historyDiskCacheDir()
	if dir == "" || aid == "" || sid == "" {
		return
	}
	pattern := filepath.Join(dir, historyDiskSessionPrefix(aid, sid)+"_*.hcache")
	matches, err := filepath.Glob(pattern)
	if err != nil {
		return
	}
	for _, p := range matches {
		_ = os.Remove(p)
	}
}

func pruneHistoryDiskCacheDir(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type fileInfo struct {
		path    string
		modTime time.Time
	}
	now := time.Now()
	var kept []fileInfo
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".hcache") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		full := filepath.Join(dir, e.Name())
		if now.Sub(info.ModTime()) > historyDiskCacheMaxAge {
			_ = os.Remove(full)
			continue
		}
		kept = append(kept, fileInfo{path: full, modTime: info.ModTime()})
	}
	if len(kept) <= historyDiskCacheMaxFiles {
		return
	}
	sort.Slice(kept, func(i, j int) bool {
		return kept[i].modTime.Before(kept[j].modTime)
	})
	excess := len(kept) - historyDiskCacheMaxFiles
	for i := 0; i < excess; i++ {
		_ = os.Remove(kept[i].path)
	}
}
