package noosphere

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/aiprovider"
	"astrorder.dev/app-server/internal/llmcompat"
	"astrorder.dev/app-server/internal/store"
)

// Mirror reasons over a question, message, or dilemma using the user's calibrated Noosphere
// (Identity + Principles + Entities + Memories). Uses configured helper LLM when available,
// and gracefully falls back to a crisp local cognitive resonance analysis otherwise.
func (r *Repository) Mirror(ctx context.Context, httpClient *http.Client, req MirrorRequest) (MirrorResponse, error) {
	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		return MirrorResponse{}, fmt.Errorf("%w: prompt is required", ErrInvalidInput)
	}
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return MirrorResponse{}, err
	}
	realmID := r.ResolveRealmID(ctx, req.RealmID)
	var targetRealm *Realm
	if realms, rErr := r.ListRealms(ctx); rErr == nil {
		for i := range realms {
			if realms[i].ID == realmID {
				targetRealm = &realms[i]
				break
			}
		}
	}

	capsule, err := r.BuildMindCapsule(ctx, CapsuleOptions{
		RealmID:      realmID,
		Query:        prompt,
		MaxChars:     3200,
		IncludeItems: true,
	})
	if err != nil {
		return MirrorResponse{}, err
	}

	identity, _ := r.GetIdentity(ctx)
	owner := identity.OwnerName
	if owner == "" {
		owner = "本尊"
	}

	systemPrompt := fmt.Sprintf(
		"你是【%s】的数字意识镜像（星序 · 识海）。请严格站在【%s】本人的身份、价值观、红线原则、权衡尺度与表达风格来推演并回答问题。\n"+
			"输出要求：\n"+
			"1. 结论先行：直接给出如果是完全清醒的【%s】本人会怎么拍板/定调；\n"+
			"2. 原则对照：明确指出触发了哪几条硬底线、权衡尺度或职责边界（不要胡编不存在的原则）；\n"+
			"3. 关键人脉与历史参照：结合下方识海里关联的人/项目/历史记忆；\n"+
			"4. 行动建议与可直接发送的话术（如适用）。\n\n%s",
		owner, owner, owner, capsule.Text,
	)

	var llmCfg aiprovider.ResolvedModel
	if strings.TrimSpace(req.ProviderID) != "" {
		if resolved, ok := aiprovider.Resolve(ctx, r.store, req.ProviderID, req.Model); ok {
			llmCfg = resolved
		}
	}
	if !llmCfg.IsConfigured() {
		llmCfg = resolveDefaultHelperLLM(ctx, r.store)
		if m := strings.TrimSpace(req.Model); m != "" {
			llmCfg.Model = m
		}
	}

	wantLocal := strings.EqualFold(strings.TrimSpace(req.Mode), "local")
	safety := EvaluateLLMChannelSafety(ctx, r.store, targetRealm, prompt, llmCfg)
	blockedExternal := !wantLocal && llmCfg.IsConfigured() && safety.RequiresGuard && !safety.SafeForSensitive && !req.AllowExternalLLM

	resp := MirrorResponse{
		OK:                      true,
		Mode:                    "local",
		LLMConfigured:           llmCfg.IsConfigured(),
		Model:                   llmCfg.Model,
		RealmID:                 capsule.RealmID,
		RealmName:               capsule.RealmName,
		MatchedPrinciples:       nonNilSlice(capsule.Principles),
		MatchedEntities:         nonNilSlice(capsule.Entities),
		MatchedMemories:         nonNilSlice(capsule.Memories),
		CapsulePrompt:           systemPrompt + "\n\n【待推演事项】\n" + prompt,
		SecurityChannel:         safety.Channel,
		SecurityBlockedExternal: blockedExternal,
		SecurityWarning:         safety.Warning,
	}

	if !wantLocal && llmCfg.IsConfigured() && !blockedExternal {
		client := httpClient
		if client == nil {
			client = &http.Client{Timeout: 90 * time.Second}
		}
		callCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
		res, callErr := llmcompat.CompleteChat(callCtx, client, llmCfg.ToChatRequest(2048, []llmcompat.ChatMessage{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: prompt},
		}))
		cancel()
		if callErr == nil && res.Status < 400 && strings.TrimSpace(res.Content) != "" {
			resp.Mode = "llm"
			resp.Answer = strings.TrimSpace(res.Content)
		}
	}

	if resp.Answer == "" {
		resp.Answer = buildLocalResonanceAnswer(owner, capsule, prompt, resp.SecurityWarning)
	}

	if req.SaveAsMemory {
		entIDs := make([]string, 0, len(resp.MatchedEntities))
		for i, e := range resp.MatchedEntities {
			if i >= 5 {
				break
			}
			entIDs = append(entIDs, e.ID)
		}
		targetRealm := capsule.RealmID
		if targetRealm == "" {
			targetRealm = "realm_work"
		}
		saved, mErr := r.AddMemory(ctx, Memory{
			RealmID:    targetRealm,
			Kind:       "insight",
			Title:      "快速推演：" + trimRunes(prompt, 36),
			Content:    "【提问】" + prompt + "\n\n【推演结论】\n" + trimRunes(resp.Answer, 900),
			Impact:     "medium",
			OccurredAt: r.nowRFC3339(),
			EntityIDs:  entIDs,
			Tags:       []string{"快速推演"},
			Provenance: Provenance{
				SourceType:  "mirror",
				SourceTitle: "识海快速推演",
				Quote:       trimRunes(prompt, 120),
			},
		})
		if mErr == nil {
			resp.SavedMemory = &saved
		}
	}

	return resp, nil
}

// Capture quickly records a thought, chat quote, decision, or life trace into a Realm's Chronicle,
// automatically linking any recognized Entities mentioned in the text.
func (r *Repository) Capture(ctx context.Context, req CaptureRequest) (Memory, error) {
	if strings.TrimSpace(req.Content) == "" && strings.TrimSpace(req.Title) == "" {
		return Memory{}, fmt.Errorf("%w: content is required", ErrInvalidInput)
	}
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return Memory{}, err
	}
	realmID := r.ResolveRealmID(ctx, req.RealmID)
	if realmID == "" {
		realmID = "realm_work"
	}
	entities, _ := r.ListEntities(ctx, realmID)
	resolvedRefs := make([]string, 0, len(req.EntityRefs))
	for _, rawRef := range cleanStrings(req.EntityRefs) {
		matchedID := ""
		for _, e := range entities {
			if e.ID == rawRef || (e.SourceRef != "" && strings.EqualFold(e.SourceRef, rawRef)) || strings.EqualFold(e.Name, rawRef) {
				matchedID = e.ID
				break
			}
			for _, al := range e.Aliases {
				if strings.EqualFold(strings.TrimSpace(al), rawRef) {
					matchedID = e.ID
					break
				}
			}
			if matchedID != "" {
				break
			}
		}
		if matchedID != "" {
			resolvedRefs = append(resolvedRefs, matchedID)
		}
	}
	autoLinked := matchMentionedEntityIDs(req.Title+" "+req.Content, entities)
	mergedEntities := cleanStrings(append(append(append([]string(nil), req.EntityIDs...), resolvedRefs...), autoLinked...))

	supersedes := strings.TrimSpace(req.SupersedesID)
	if supersedes == "" {
		supersedes = strings.TrimSpace(req.SupersedesRef)
	}

	return r.AddMemory(ctx, Memory{
		RealmID:          realmID,
		Kind:             req.Kind,
		Title:            req.Title,
		Content:          req.Content,
		Impact:           req.Impact,
		Status:           req.Status,
		SupersedesID:     supersedes,
		SupersededReason: req.SupersededReason,
		OccurredAt:       req.OccurredAt,
		EntityIDs:        mergedEntities,
		Tags:             req.Tags,
		Pinned:           req.Pinned,
		SourceRef:        req.SourceRef,
		Provenance: Provenance{
			SourceType:  "manual",
			SourceTitle: "识海随手记",
		},
	})
}

func resolveDefaultHelperLLM(ctx context.Context, st *store.Store) aiprovider.ResolvedModel {
	if st == nil {
		return aiprovider.ResolvedModel{}
	}
	return aiprovider.ResolveDefault(ctx, st)
}

func buildLocalResonanceAnswer(owner string, capsule MindCapsuleResponse, prompt string, securityWarning string) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("### %s · 识海本地推演（%s）\n\n", owner, capsule.RealmName))
	if strings.TrimSpace(securityWarning) != "" {
		b.WriteString("> **安全提示**：" + strings.TrimSpace(securityWarning) + "\n\n")
	} else {
		b.WriteString("> 当前未配置通用辅助 AI 模型，已基于你的识海原则、星图节点与历史记忆完成本地检索；可点击下方「带上下文开启会话」交由主力 Agent 展开。\n\n")
	}

	if len(capsule.Principles) > 0 {
		b.WriteString("#### 1. 命中的核心原则\n")
		limit := minInt(len(capsule.Principles), 4)
		for i := 0; i < limit; i++ {
			p := capsule.Principles[i]
			b.WriteString(fmt.Sprintf("- **【%s】%s**：%s\n", principleCategoryLabel(p.Category), p.Title, p.Statement))
		}
		b.WriteString("\n")
	}
	if len(capsule.Entities) > 0 {
		b.WriteString("#### 2. 关联节点（人物 / 项目 / 系统）\n")
		limit := minInt(len(capsule.Entities), 5)
		for i := 0; i < limit; i++ {
			e := capsule.Entities[i]
			if e.Summary != "" {
				b.WriteString(fmt.Sprintf("- **%s**（%s）：%s\n", e.Name, entityKindLabel(e.Kind), trimRunes(e.Summary, 90)))
			} else {
				b.WriteString(fmt.Sprintf("- **%s**（%s）\n", e.Name, entityKindLabel(e.Kind)))
			}
		}
		b.WriteString("\n")
	}
	if len(capsule.Memories) > 0 {
		b.WriteString("#### 3. 历史决策与记忆参考\n")
		limit := minInt(len(capsule.Memories), 4)
		for i := 0; i < limit; i++ {
			m := capsule.Memories[i]
			dateStr := m.OccurredAt
			if len(dateStr) >= 10 {
				dateStr = dateStr[:10]
			}
			b.WriteString(fmt.Sprintf("- **[%s] %s**：%s\n", dateStr, m.Title, trimRunes(m.Content, 110)))
		}
		b.WriteString("\n")
	}
	b.WriteString("#### 4. 推演建议\n")
	b.WriteString(fmt.Sprintf("- 围绕「%s」，请优先对照上述红线与边界判断是否需要亲自处理，其余非原则性细节可按既有标准委派推进。\n", trimRunes(prompt, 70)))
	return strings.TrimSpace(b.String())
}
