package imbridge

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/decision"
)

const (
	imImageAutoRouteConfidence = 0.82
	imImageTriageTimeout       = 8 * time.Second
)

func isImageAttachment(att InboundAttachment) bool {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(att.MediaType)), "image/") {
		return true
	}
	switch strings.ToLower(filepath.Ext(strings.TrimSpace(att.FileName))) {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif":
		return true
	default:
		return false
	}
}

func (s *Service) collectImageInputs(msg InboundMessage) ([]decision.ImageInput, string) {
	inputs := make([]decision.ImageInput, 0, 2)
	firstName := ""
	for _, att := range msg.Attachments {
		if len(att.Data) == 0 || !isImageAttachment(att) {
			continue
		}
		if firstName == "" {
			firstName = att.FileName
		}
		inputs = append(inputs, decision.ImageInput{
			MediaType: att.MediaType,
			Data:      att.Data,
		})
		if len(inputs) >= 2 {
			break
		}
	}
	return inputs, firstName
}

// triageInboundImages runs a bounded multimodal classification on inbound IM images.
// Fails open (returns nil) when no decision model is configured, blocked, or times out.
func (s *Service) triageInboundImages(ctx context.Context, msg InboundMessage, includeBots bool) *decision.ImageTriageVerdict {
	if s.options.Store == nil || len(msg.Attachments) == 0 {
		return nil
	}
	inputs, firstName := s.collectImageInputs(msg)
	if len(inputs) == 0 {
		return nil
	}

	var botOpts []decision.ImageTriageBotOption
	if includeBots && s.options.BotDispatcher != nil {
		if bots, err := s.ListBots(ctx); err == nil && len(bots) > 0 {
			botOpts = make([]decision.ImageTriageBotOption, 0, len(bots))
			for _, b := range bots {
				botOpts = append(botOpts, decision.ImageTriageBotOption{
					ID:          b.ID,
					Name:        b.Name,
					Description: b.Description,
				})
			}
		}
	}

	triageCtx, cancel := context.WithTimeout(ctx, imImageTriageTimeout)
	defer cancel()

	verdict, err := decision.EvaluateImageTriage(triageCtx, s.options.Store, decision.ImageTriageRequest{
		Source:        "im",
		Channel:       msg.Channel,
		FileName:      firstName,
		Caption:       strings.TrimSpace(msg.Text),
		Images:        inputs,
		CandidateBots: botOpts,
		HTTPClient:    s.options.HTTPClient,
	})
	if err != nil {
		return nil
	}
	return verdict
}

func formatUnboundImageTriageHeader(v *decision.ImageTriageVerdict) string {
	if v == nil {
		return ""
	}
	var lines []string
	lines = append(lines, fmt.Sprintf("📷 已识别图片类型：【%s】", firstNonEmpty(v.CategoryLabel, v.Category)))
	if v.HasClearSecret {
		lines = append(lines, "⚠️ 敏感信息提醒：图片中疑似包含明文密钥、令牌或密码，请确认后再发送给外部模型。")
	}
	if v.SuggestedBotName != "" {
		lines = append(lines, fmt.Sprintf("💡 推荐交由 Bot「%s」处理，可发送：/bot %s", v.SuggestedBotName, v.SuggestedBotName))
	}
	return strings.Join(lines, "\n")
}
