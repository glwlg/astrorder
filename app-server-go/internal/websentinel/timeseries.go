package websentinel

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/imbridge"
)

const (
	kvSeriesKey         = "price_series_v1"
	maxTrackedItems     = 300
	maxPointsPerItem    = 60
	priceDropThreshold  = -0.05 // -5% triggers price drop alert
)

// SeriesPoint captures one historical price/metric observation.
type SeriesPoint struct {
	Timestamp string  `json:"timestamp"`
	Value     float64 `json:"value"`
	Sales     string  `json:"sales,omitempty"`
}

// TrackedItem stores price/metric history for one monitored product or KPI.
type TrackedItem struct {
	Key            string        `json:"key"`
	Title          string        `json:"title"`
	URL            string        `json:"url,omitempty"`
	Shop           string        `json:"shop,omitempty"`
	ImageURL       string        `json:"image_url,omitempty"`
	Unit           string        `json:"unit,omitempty"`
	CurrentValue   float64       `json:"current_value"`
	PreviousValue  *float64      `json:"previous_value,omitempty"`
	MinValue       float64       `json:"min_value"`
	MaxValue       float64       `json:"max_value"`
	DeltaPercent   float64       `json:"delta_percent"`
	IsAllTimeLow   bool          `json:"is_all_time_low"`
	LastSales      string        `json:"last_sales,omitempty"`
	LastUpdatedAt  string        `json:"last_updated_at"`
	Points         []SeriesPoint `json:"points"`
}

// SeriesIngestRow represents one scraped product/metric row submitted for time-series tracking.
type SeriesIngestRow struct {
	Key      string `json:"key,omitempty"`
	Title    string `json:"title"`
	URL      string `json:"url,omitempty"`
	Shop     string `json:"shop,omitempty"`
	ImageURL string `json:"image_url,omitempty"`
	Price    string `json:"price"`
	Sales    string `json:"sales,omitempty"`
	Unit     string `json:"unit,omitempty"`
}

// SeriesIngestRequest records one batch of scraped rows and optionally alerts on price drops / all-time lows.
type SeriesIngestRequest struct {
	TaskName       string            `json:"task_name,omitempty"`
	AlertOnDrop    bool              `json:"alert_on_drop"`
	NotifyIM       bool              `json:"notify_im"`
	IMChannel      string            `json:"im_channel,omitempty"`
	Rows           []SeriesIngestRow `json:"rows"`
}

// SeriesAlert describes a detected price drop or new historical low.
type SeriesAlert struct {
	Key          string  `json:"key"`
	Title        string  `json:"title"`
	URL          string  `json:"url,omitempty"`
	Kind         string  `json:"kind"` // all_time_low | price_drop
	OldValue     float64 `json:"old_value"`
	NewValue     float64 `json:"new_value"`
	DeltaPercent float64 `json:"delta_percent"`
}

// SeriesIngestResponse summarizes tracked points and triggered drop alerts.
type SeriesIngestResponse struct {
	OK           bool          `json:"ok"`
	Ingested     int           `json:"ingested"`
	TotalTracked int           `json:"total_tracked"`
	Alerts       []SeriesAlert `json:"alerts"`
}

func makeItemKey(url, title string) string {
	norm := strings.TrimSpace(url)
	if norm == "" {
		norm = strings.ToLower(strings.TrimSpace(title))
	} else {
		// Strip query tracking fragments for stable product identity
		if idx := strings.Index(norm, "#"); idx > 0 {
			norm = norm[:idx]
		}
	}
	sum := sha256.Sum256([]byte(norm))
	return "itm_" + hex.EncodeToString(sum[:6])
}

func parseNumericMetric(raw string) (float64, bool) {
	cleaned := strings.ReplaceAll(strings.TrimSpace(raw), ",", "")
	if cleaned == "" {
		return 0, false
	}
	var buf strings.Builder
	dotSeen := false
	digitSeen := false
	for _, r := range cleaned {
		if r >= '0' && r <= '9' {
			buf.WriteRune(r)
			digitSeen = true
		} else if r == '.' && digitSeen && !dotSeen {
			buf.WriteRune(r)
			dotSeen = true
		} else if digitSeen {
			break
		}
	}
	if !digitSeen {
		return 0, false
	}
	v, err := strconv.ParseFloat(buf.String(), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
		return 0, false
	}
	return v, true
}

func (s *Service) loadSeriesLocked(ctx context.Context) {
	if s.storage == nil {
		return
	}
	if kv, err := s.storage.GetKV(ctx, PluginID); err == nil && kv != nil {
		if raw, ok := kv[kvSeriesKey]; ok && raw != nil {
			if encoded, err := json.Marshal(raw); err == nil {
				var items map[string]TrackedItem
				if json.Unmarshal(encoded, &items) == nil && items != nil {
					s.series = items
				}
			}
		}
	}
}

func (s *Service) persistSeriesLocked(ctx context.Context) {
	if s.storage == nil {
		return
	}
	_, _ = s.storage.SetKV(ctx, PluginID, map[string]any{kvSeriesKey: s.series}, false)
}

// ListTrackedSeries returns tracked items sorted by most recently updated.
func (s *Service) ListTrackedSeries() []TrackedItem {
	s.mu.Lock()
	out := make([]TrackedItem, 0, len(s.series))
	for _, it := range s.series {
		out = append(out, it)
	}
	s.mu.Unlock()
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].LastUpdatedAt > out[j].LastUpdatedAt
	})
	return out
}

// DeleteTrackedSeries removes one tracked item by key.
func (s *Service) DeleteTrackedSeries(ctx context.Context, key string) {
	s.mu.Lock()
	delete(s.series, strings.TrimSpace(key))
	s.persistSeriesLocked(ctx)
	s.mu.Unlock()
}

// ClearTrackedSeries wipes all historical tracked price/metric series.
func (s *Service) ClearTrackedSeries(ctx context.Context) {
	s.mu.Lock()
	s.series = map[string]TrackedItem{}
	s.persistSeriesLocked(ctx)
	s.mu.Unlock()
}

// IngestSeries records scraped product/metric observations and fires alerts on price drops / all-time lows.
func (s *Service) IngestSeries(ctx context.Context, req SeriesIngestRequest) SeriesIngestResponse {
	now := time.Now().UTC().Format(time.RFC3339)
	alerts := []SeriesAlert{}
	ingested := 0

	red := s.newRedactor(ctx, "websentinel:series", "", req.TaskName, "websentinel.series", "page_content")

	s.mu.Lock()
	if s.series == nil {
		s.series = map[string]TrackedItem{}
	}
	for _, row := range req.Rows {
		val, ok := parseNumericMetric(row.Price)
		if !ok {
			continue
		}
		redTitle := red.Text(strings.TrimSpace(row.Title))
		redURL := red.URL(strings.TrimSpace(row.URL))
		redShop := red.Text(strings.TrimSpace(row.Shop))
		title := nonEmpty(redTitle, redURL, "未命名商品")
		key := strings.TrimSpace(row.Key)
		if key == "" {
			key = makeItemKey(row.URL, strings.TrimSpace(row.Title))
		}

		existing, exists := s.series[key]
		if !exists {
			s.series[key] = TrackedItem{
				Key:           key,
				Title:         title,
				URL:           redURL,
				Shop:          redShop,
				ImageURL:      strings.TrimSpace(row.ImageURL),
				Unit:          nonEmpty(strings.TrimSpace(row.Unit), "¥"),
				CurrentValue:  val,
				MinValue:      val,
				MaxValue:      val,
				DeltaPercent:  0,
				IsAllTimeLow:  true,
				LastSales:     strings.TrimSpace(row.Sales),
				LastUpdatedAt: now,
				Points:        []SeriesPoint{{Timestamp: now, Value: val, Sales: strings.TrimSpace(row.Sales)}},
			}
			ingested++
			continue
		}

		prevVal := existing.CurrentValue
		prevMin := existing.MinValue
		deltaPct := 0.0
		if prevVal > 0 {
			deltaPct = math.Round(((val-prevVal)/prevVal)*1000) / 10
		}

		if title != "" {
			existing.Title = title
		}
		if redURL != "" {
			existing.URL = redURL
		}
		if redShop != "" {
			existing.Shop = redShop
		}
		if strings.TrimSpace(row.ImageURL) != "" {
			existing.ImageURL = strings.TrimSpace(row.ImageURL)
		}
		if strings.TrimSpace(row.Sales) != "" {
			existing.LastSales = strings.TrimSpace(row.Sales)
		}

		existing.PreviousValue = &prevVal
		existing.CurrentValue = val
		existing.DeltaPercent = deltaPct
		if val < existing.MinValue || existing.MinValue == 0 {
			existing.MinValue = val
		}
		if val > existing.MaxValue {
			existing.MaxValue = val
		}
		existing.IsAllTimeLow = val <= existing.MinValue
		existing.LastUpdatedAt = now
		existing.Points = append(existing.Points, SeriesPoint{
			Timestamp: now,
			Value:     val,
			Sales:     strings.TrimSpace(row.Sales),
		})
		if len(existing.Points) > maxPointsPerItem {
			existing.Points = existing.Points[len(existing.Points)-maxPointsPerItem:]
		}
		s.series[key] = existing
		ingested++

		if req.AlertOnDrop && prevVal > 0 {
			if val < prevMin {
				alerts = append(alerts, SeriesAlert{
					Key:          key,
					Title:        existing.Title,
					URL:          existing.URL,
					Kind:         "all_time_low",
					OldValue:     prevVal,
					NewValue:     val,
					DeltaPercent: deltaPct,
				})
			} else if (val-prevVal)/prevVal <= priceDropThreshold {
				alerts = append(alerts, SeriesAlert{
					Key:          key,
					Title:        existing.Title,
					URL:          existing.URL,
					Kind:         "price_drop",
					OldValue:     prevVal,
					NewValue:     val,
					DeltaPercent: deltaPct,
				})
			}
		}
	}

	// Evict oldest tracked items if over maxTrackedItems
	if len(s.series) > maxTrackedItems {
		keys := make([]string, 0, len(s.series))
		for k := range s.series {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			return s.series[keys[i]].LastUpdatedAt < s.series[keys[j]].LastUpdatedAt
		})
		for _, k := range keys[:len(s.series)-maxTrackedItems] {
			delete(s.series, k)
		}
	}
	total := len(s.series)
	s.persistSeriesLocked(ctx)
	s.mu.Unlock()
	red.RecordAudit(ctx, PluginID, "价格趋势追踪")

	if len(alerts) > 0 {
		lines := make([]string, 0, len(alerts)+1)
		lines = append(lines, fmt.Sprintf("【网页哨兵 · 降价/史低提醒】发现 %d 款商品降价：", len(alerts)))
		for i, a := range alerts {
			if i >= 5 {
				break
			}
			tag := "降价"
			if a.Kind == "all_time_low" {
				tag = "跌破史低"
			}
			lines = append(lines, fmt.Sprintf("- [%s] %s：¥%g → ¥%g（%.1f%%）", tag, truncateRunes(a.Title, 32), a.OldValue, a.NewValue, a.DeltaPercent))
		}
		summaryMsg := strings.Join(lines, "\n")

		if s.options.EventPub != nil {
			_ = s.options.EventPub.Publish(ctx, "notification.created", map[string]any{
				"key":             "web-sentinel-drop:" + strconv.FormatInt(time.Now().Unix(), 10),
				"kind":            "approval_pending",
				"title":           fmt.Sprintf("网页哨兵 · %d 款追踪商品降价", len(alerts)),
				"message":         truncateRunes(summaryMsg, 200),
				"agent_id":        PluginID,
				"session_id":      "series",
				"target_path":     PagePath + "?tab=trends",
				"skip_im_forward": true,
				"created_at":      now,
			})
		}
		if req.NotifyIM && s.options.IM != nil {
			_, _ = s.options.IM.Send(ctx, imbridge.SendRequest{
				Channel:     strings.TrimSpace(req.IMChannel),
				Kind:        imbridge.SendKindText,
				Text:        summaryMsg,
				QueueOnMiss: true,
			})
		}
	}

	if s.options.EventPub != nil && ingested > 0 {
		_ = s.options.EventPub.Publish(ctx, "web_sentinel.series_updated", map[string]any{
			"ingested":      ingested,
			"total_tracked": total,
			"alerts":        len(alerts),
		})
	}

	return SeriesIngestResponse{
		OK:           true,
		Ingested:     ingested,
		TotalTracked: total,
		Alerts:       alerts,
	}
}
