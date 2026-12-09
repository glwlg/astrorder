package noosphere

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"astrorder.dev/app-server/internal/aiprovider"
	"astrorder.dev/app-server/internal/llmcompat"
	"astrorder.dev/app-server/internal/meetings"
)

var defaultForbiddenCliches = []string{
	"赋能", "抓手", "颗粒度", "底层逻辑", "组合拳",
	"首先…其次…最后", "总的来说", "非常感谢您的理解与支持", "亲爱的",
}

var candidateOwnerPhrases = []string{
	"先说结论", "最小闭环", "守住底线", "阶段产物", "明确排期",
	"先跑通", "不画大饼", "可维护性", "直接对齐", "按节点来",
	"兜底方案", "先同步个气", "风险前置", "别等最后一天",
}

// styleDNAPrefKey scopes Style DNA profiles per Realm so Work / Invest / Life never overwrite each other.
func styleDNAPrefKey(realmID string) string {
	rid := strings.TrimSpace(realmID)
	if rid == "" {
		return PrefStyleDNA
	}
	return "noosphere.style_dna.v1." + rid
}

// LoadCachedStyleDNA reads the realm-scoped Style DNA profile with fallback to the legacy key for realm_work.
func (r *Repository) LoadCachedStyleDNA(ctx context.Context, realmRef string) (StyleDNAProfile, bool) {
	if r.store == nil {
		return StyleDNAProfile{}, false
	}
	realmID := r.ResolveRealmID(ctx, realmRef)
	var out StyleDNAProfile
	if ok, err := r.readJSON(ctx, styleDNAPrefKey(realmID), &out); err == nil && ok {
		return out, true
	}
	if realmID == "" || realmID == "realm_work" {
		if ok, err := r.readJSON(ctx, PrefStyleDNA, &out); err == nil && ok {
			return out, true
		}
	}
	return StyleDNAProfile{}, false
}

// normalizeToneRole maps user/attribute tone labels onto canonical audience roles.
func normalizeToneRole(raw string) string {
	low := strings.ToLower(strings.TrimSpace(raw))
	switch low {
	case "family", "家人", "亲人", "伴侣", "父母", "家庭", "配偶", "子女":
		return "family"
	case "friend", "friends", "挚友", "好友", "朋友", "闺蜜", "哥们":
		return "friend"
	case "advisor", "analyst", "broker", "counsel", "doctor", "顾问", "投顾", "分析师", "券商", "理财师", "律师", "医生":
		return "advisor"
	case "familiar", "casual", "casual_familiar", "direct_casual", "close", "熟人", "熟人直给", "口语直给":
		return "familiar"
	case "leadership", "exec", "boss", "formal", "formal_exec", "上级", "领导", "汇报":
		return "leadership"
	case "vendor", "vendor_firm", "external", "supplier", "厂商", "乙方", "外部":
		return "vendor"
	case "team", "team_direct", "internal", "squad", "团队", "团队内部", "组内":
		return "team"
	case "peer", "peer_direct", "cross_team", "平级", "跨组":
		return "peer"
	default:
		return ""
	}
}

func (r *Repository) loadAllVoiceSamples(ctx context.Context) []VoiceSample {
	var all []VoiceSample
	if r.store != nil {
		_, _ = r.readJSON(ctx, PrefVoiceSamples, &all)
	}
	if all == nil {
		return []VoiceSample{}
	}
	return all
}

// ListVoiceSamples returns saved authentic owner message samples filtered by realm and optional target/role.
func (r *Repository) ListVoiceSamples(ctx context.Context, realmRef, targetFilter string) ([]VoiceSample, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return nil, err
	}
	realmID := r.ResolveRealmID(ctx, realmRef)
	tf := strings.ToLower(strings.TrimSpace(targetFilter))
	all := r.loadAllVoiceSamples(ctx)
	out := make([]VoiceSample, 0, len(all))
	for _, s := range all {
		if realmID != "" && s.RealmID != "" && s.RealmID != realmID {
			continue
		}
		if tf != "" {
			hay := strings.ToLower(s.TargetName + " " + s.TargetEntityID + " " + s.AudienceRole + " " + s.Note + " " + s.SampleText)
			if !strings.Contains(hay, tf) {
				continue
			}
		}
		out = append(out, s)
	}
	return out, nil
}

// AddVoiceSample records an authentic verbatim owner message (e.g. a real WeChat/IM reply)
// into the Style DNA library and optionally updates the target person's tone_profile attribute.
func (r *Repository) AddVoiceSample(ctx context.Context, in VoiceSample) (VoiceSample, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return VoiceSample{}, err
	}
	in.SampleText = strings.TrimSpace(in.SampleText)
	if in.SampleText == "" {
		return VoiceSample{}, fmt.Errorf("%w: sample_text is required", ErrInvalidInput)
	}
	in.RealmID = r.ResolveRealmID(ctx, in.RealmID)
	if in.RealmID == "" {
		in.RealmID = "realm_work"
	}
	in.TargetName = strings.TrimSpace(in.TargetName)
	in.TargetEntityID = strings.TrimSpace(in.TargetEntityID)
	in.Channel = strings.ToLower(strings.TrimSpace(in.Channel))
	in.Note = strings.TrimSpace(in.Note)

	var matchedEnt *Entity
	if in.TargetEntityID != "" || in.TargetName != "" {
		entities, _ := r.ListEntities(ctx, in.RealmID)
		query := in.TargetEntityID
		if query == "" {
			query = in.TargetName
		}
		if ent, ok := resolveEntityByRefOrName(entities, query); ok {
			matchedEnt = &ent
		} else if in.TargetEntityID != "" && in.TargetName != "" {
			if ent, ok := resolveEntityByRefOrName(entities, in.TargetName); ok {
				matchedEnt = &ent
			}
		}
	}
	if matchedEnt != nil {
		in.TargetEntityID = matchedEnt.ID
		if in.TargetName == "" {
			in.TargetName = matchedEnt.Name
		}
	}

	normRole := normalizeToneRole(in.AudienceRole)
	if normRole == "" {
		if matchedEnt != nil {
			rels, _ := r.ListRelations(ctx, in.RealmID)
			normRole = inferEntityAudienceRole(matchedEnt, rels, nil)
		} else {
			switch realmDomainKind(nil, in.RealmID) {
			case "life":
				normRole = "family"
			case "invest":
				normRole = "advisor"
			default:
				normRole = "familiar"
			}
		}
	}
	in.AudienceRole = normRole
	if in.ID == "" {
		in.ID = randomID("vs")
	}
	in.CreatedAt = r.nowRFC3339()

	r.mu.Lock()
	all := r.loadAllVoiceSamples(ctx)
	next := append([]VoiceSample{in}, all...)
	if len(next) > maxVoiceSamples {
		next = next[:maxVoiceSamples]
	}
	err := r.writeJSON(ctx, PrefVoiceSamples, next)
	r.mu.Unlock()
	if err != nil {
		return VoiceSample{}, err
	}

	if matchedEnt != nil && strings.EqualFold(matchedEnt.Kind, "person") && in.AudienceRole != "" {
		_, _ = r.UpsertEntity(ctx, Entity{
			ID:         matchedEnt.ID,
			RealmID:    matchedEnt.RealmID,
			Kind:       matchedEnt.Kind,
			Name:       matchedEnt.Name,
			Attributes: map[string]any{"tone_profile": in.AudienceRole},
		})
	}
	return in, nil
}

// DeleteVoiceSample removes a voice sample by ID.
func (r *Repository) DeleteVoiceSample(ctx context.Context, id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return fmt.Errorf("%w: id is required", ErrInvalidInput)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	all := r.loadAllVoiceSamples(ctx)
	next := make([]VoiceSample, 0, len(all))
	found := false
	for _, s := range all {
		if s.ID == id {
			found = true
			continue
		}
		next = append(next, s)
	}
	if !found {
		return ErrNotFound
	}
	return r.writeJSON(ctx, PrefVoiceSamples, next)
}

// AnalyzeStyleDNA mines the owner's realm-scoped diarized meeting utterances, saved Voice Samples,
// past decisions, and principles to construct a Counterparty-Aware Style DNA profile (Engine 5).
func (r *Repository) AnalyzeStyleDNA(ctx context.Context, realmRef string) (StyleDNAProfile, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return StyleDNAProfile{}, err
	}
	realmID := r.ResolveRealmID(ctx, realmRef)
	var activeRealm *Realm
	if realmID != "" {
		if realms, err := r.ListRealms(ctx); err == nil {
			for i := range realms {
				if realms[i].ID == realmID {
					cp := realms[i]
					activeRealm = &cp
					break
				}
			}
		}
	}
	domain := realmDomainKind(activeRealm, realmID)

	identity, _ := r.GetIdentity(ctx)
	entities, _ := r.ListEntities(ctx, realmID)
	relations, _ := r.ListRelations(ctx, realmID)
	allDecisions := r.loadAllDecisions(ctx)
	decisions := make([]DecisionRecord, 0, len(allDecisions))
	for _, d := range allDecisions {
		if realmID != "" && d.RealmID != "" && d.RealmID != realmID {
			continue
		}
		decisions = append(decisions, d)
	}
	voiceSamples, _ := r.ListVoiceSamples(ctx, realmID, "")
	selfTokens := buildSelfTokens(identity, entities)
	var selfEnt *Entity
	for i := range entities {
		if entities[i].IsSelf {
			cp := entities[i]
			selfEnt = &cp
			break
		}
	}

	ownerUtterances := make([]string, 0, 64)
	if r.store != nil {
		if recs, err := meetings.ListMeetings(ctx, r.store); err == nil {
			for _, rec := range recs {
				if activeRealm != nil {
					if !r.projectBelongsToRealm(ctx, rec.ProjectKey, *activeRealm, domain == "work") {
						continue
					}
				}
				for _, seg := range rec.Segments {
					txt := strings.TrimSpace(seg.Text)
					if len([]rune(txt)) < 6 {
						continue
					}
					if seg.Speaker != "" && isOwnerSelf(seg.Speaker, selfTokens) {
						ownerUtterances = append(ownerUtterances, txt)
					}
				}
			}
		}
	}

	// Calculate average sentence length & detect recurring authentic owner phrases
	totalRunes := 0
	for _, u := range ownerUtterances {
		totalRunes += len([]rune(u))
	}
	for _, s := range voiceSamples {
		totalRunes += len([]rune(strings.TrimSpace(s.SampleText)))
	}
	for _, d := range decisions {
		if strings.TrimSpace(d.ReadyScript) != "" {
			totalRunes += len([]rune(d.ReadyScript))
		}
	}
	avgLen := 26
	denom := len(ownerUtterances) + len(voiceSamples) + len(decisions)
	if denom > 0 && totalRunes > 0 {
		avgLen = totalRunes / denom
		if avgLen < 12 {
			avgLen = 14
		}
		if avgLen > 68 {
			avgLen = 68
		}
	}

	corpus := strings.Join(ownerUtterances, "\n")
	for _, s := range voiceSamples {
		corpus += "\n" + s.SampleText
	}
	for _, d := range decisions {
		corpus += "\n" + d.Verdict + " " + d.ReadyScript
	}
	type phraseFreq struct {
		p string
		c int
	}
	freqs := make([]phraseFreq, 0, len(candidateOwnerPhrases))
	for _, ph := range candidateOwnerPhrases {
		c := strings.Count(corpus, ph)
		freqs = append(freqs, phraseFreq{p: ph, c: c})
	}
	sort.SliceStable(freqs, func(i, j int) bool {
		return freqs[i].c > freqs[j].c
	})
	signature := make([]string, 0, 6)
	for _, pf := range freqs {
		if pf.c > 0 || (domain == "work" && len(signature) < 5) {
			signature = append(signature, pf.p)
		}
		if len(signature) >= 6 {
			break
		}
	}
	if len(signature) == 0 {
		switch domain {
		case "life":
			signature = []string{"怎么舒服怎么来", "别太累着", "咱们提前定一下", "有空聊", "先照顾好自己"}
		case "invest":
			signature = []string{"先看下行风险", "按纪律来", "仓位留余地", "看证据不猜顶底", "先算清赔率"}
		default:
			signature = []string{"先说结论", "最小闭环", "守住底线", "明确排期", "风险前置"}
		}
	}

	// Count entity composition to calibrate audience profiles
	counts := map[string]int{
		"family": 0, "friend": 0, "advisor": 0,
		"familiar": 0, "leadership": 0, "vendor": 0, "team": 0, "peer": 0,
	}
	for i := range entities {
		e := entities[i]
		if e.IsSelf {
			continue
		}
		role := inferEntityAudienceRole(&e, relations, selfEnt)
		counts[role]++
	}
	for _, s := range voiceSamples {
		if role := normalizeToneRole(s.AudienceRole); role != "" {
			counts[role]++
		}
	}

	ownerName := fallbackString(strings.TrimSpace(identity.OwnerName), "我")
	coreStyle := ""
	switch domain {
	case "life":
		coreStyle = fmt.Sprintf("温暖自然、真诚直白、有分寸不客套（平均句长约 %d 字）", avgLen)
	case "invest":
		coreStyle = fmt.Sprintf("理性克制、数据先行、边界清晰、不情绪化（平均句长约 %d 字）", avgLen)
	default:
		coreStyle = fmt.Sprintf("务实短句、结论先行、风险前置、零官僚废话（平均句长约 %d 字）", avgLen)
	}
	if strings.TrimSpace(identity.VoiceStyle) != "" && (domain == "work" || realmID == "") {
		coreStyle = strings.TrimSpace(identity.VoiceStyle)
	}

	allRoleProfiles := map[string]AudienceToneProfile{
		"family": {
			Role:        "family",
			Label:       "对家人 / 亲密伙伴",
			Summary:     "温和体贴、直接表达关心与安排，不说教不摆管理架子，把时间、地点与照顾细节说清楚。",
			OpeningHint: "自然关心近况或直接同步行程安排",
			ClosingHint: "留出商量余地与贴心提醒，让家人安心",
			SampleCount: counts["family"],
		},
		"friend": {
			Role:        "friend",
			Label:       "对挚友 / 平时朋友",
			Summary:     "轻松坦诚、像微信闲聊一样顺口，不端架子不堆客套，约事直接给时间选项。",
			OpeningHint: "轻松切入，带点日常熟络感",
			ClosingHint: "自然留弹性，方便对方接话",
			SampleCount: counts["friend"],
		},
		"advisor": {
			Role:        "advisor",
			Label:       "对投顾 / 专业顾问",
			Summary:     "客观聚焦、直接抛出核心假设与风险疑问，要求数据、依据和明确约束边界。",
			OpeningHint: "直接点明标的/议题与核心关注点",
			ClosingHint: "明确希望对方补充的依据、风险项或结论",
			SampleCount: counts["advisor"],
		},
		"familiar": {
			Role:        "familiar",
			Label:       "熟人 / 口语直给",
			Summary:     "不绕弯、不堆小标题和客套，1/2 点把事说清，最后一句大白话自然收尾。",
			OpeningHint: "直接列 1/2 点要对齐的事，不寒暄不端架子",
			ClosingHint: "大白话收尾确认，像日常熟人发微信",
			SampleCount: counts["familiar"],
		},
		"leadership": {
			Role:        "leadership",
			Label:       "对上级 / 决策层",
			Summary:     "1 句先报结论与影响，给出 2 个带兜底的备选方案与明确时间点，不带裸问题上报。",
			OpeningHint: "先同步结论与边界，附带已准备好的备选方案",
			ClosingHint: "请示拍板项清晰，给足确定性预期",
			SampleCount: counts["leadership"],
		},
		"vendor": {
			Role:        "vendor",
			Label:       "对厂商 / 外部合作方",
			Summary:     "克制但寸步不让：锚定合同/交付节点与安全红线，要求可验证阶段产物，拒绝口头画饼。",
			OpeningHint: "直接对表节点与现状差异，不寒暄",
			ClosingHint: "锁死交付时间点与责任人，必要时亮明止损红线",
			SampleCount: counts["vendor"],
		},
		"team": {
			Role:        "team",
			Label:       "对团队 / 执行伙伴",
			Summary:     "自然直接、给清目标与红线，放手推进不端架子，遇阻随时拉齐。",
			OpeningHint: "直接给优先级和关键节点，口语化沟通",
			ClosingHint: "约定节点同步，有卡点直接说",
			SampleCount: counts["team"],
		},
		"peer": {
			Role:        "peer",
			Label:       "对跨部门平级协同",
			Summary:     "先对齐共同目标与边界分工，方案务实留余地，把接口与责任界面说透。",
			OpeningHint: "先确认共同目标与分工界面",
			ClosingHint: "约定下次对齐时间与对接物",
			SampleCount: counts["peer"],
		},
	}

	var roleOrder []string
	switch domain {
	case "life":
		roleOrder = []string{"family", "friend", "familiar", "advisor", "peer"}
	case "invest":
		roleOrder = []string{"advisor", "familiar", "peer", "leadership"}
	default:
		if realmID == "" {
			roleOrder = []string{"familiar", "leadership", "vendor", "team", "peer", "family", "friend", "advisor"}
		} else {
			roleOrder = []string{"familiar", "leadership", "vendor", "team", "peer"}
			for _, extra := range []string{"family", "friend", "advisor"} {
				if counts[extra] > 0 {
					roleOrder = append(roleOrder, extra)
				}
			}
		}
	}
	audienceProfiles := make([]AudienceToneProfile, 0, len(roleOrder))
	for _, rk := range roleOrder {
		if prof, ok := allRoleProfiles[rk]; ok {
			audienceProfiles = append(audienceProfiles, prof)
		}
	}

	profile := StyleDNAProfile{
		RealmID:           realmID,
		OwnerName:         ownerName,
		CoreStyle:         coreStyle,
		AvgSentenceChars:  avgLen,
		SignaturePhrases:  signature,
		ForbiddenCliches:  append([]string(nil), defaultForbiddenCliches...),
		SampledUtterances: len(ownerUtterances) + len(voiceSamples),
		SampledDecisions:  len(decisions),
		VoiceSamples:      voiceSamples,
		AudienceProfiles:  audienceProfiles,
		UpdatedAt:         r.nowRFC3339(),
	}

	if r.store != nil {
		_ = r.writeJSON(ctx, styleDNAPrefKey(realmID), profile)
	}
	return profile, nil
}

func inferEntityAudienceRole(ent *Entity, rels []Relation, selfEnt *Entity) string {
	if ent == nil {
		return "peer"
	}
	if len(ent.Attributes) > 0 {
		for _, key := range []string{"tone_profile", "audience_role", "communication_style", "tone"} {
			if raw, ok := ent.Attributes[key]; ok && raw != nil {
				if norm := normalizeToneRole(fmt.Sprintf("%v", raw)); norm != "" {
					return norm
				}
			}
		}
	}
	buf := strings.ToLower(ent.Name + " " + ent.Summary + " " + strings.Join(ent.Tags, " "))
	for _, rel := range rels {
		if rel.FromID == ent.ID || rel.ToID == ent.ID {
			buf += " " + strings.ToLower(rel.Label+" "+rel.Rel+" "+rel.Note)
		}
	}
	for _, cue := range []string{"家人", "父母", "爸爸", "妈妈", "父亲", "母亲", "妻子", "老婆", "老公", "丈夫", "配偶", "孩子", "儿子", "女儿", "伴侣", "家庭", "亲戚", "spouse", "parent", "family"} {
		if strings.Contains(buf, cue) {
			return "family"
		}
	}
	for _, cue := range []string{"挚友", "好友", "闺蜜", "哥们", "同学", "球友", "旅伴", "friend"} {
		if strings.Contains(buf, cue) {
			return "friend"
		}
	}
	for _, cue := range []string{"顾问", "投顾", "分析师", "基金经理", "券商", "理财师", "医生", "主治", "律师", "advisor", "analyst", "doctor"} {
		if strings.Contains(buf, cue) {
			return "advisor"
		}
	}
	for _, cue := range []string{"较熟", "很熟", "熟人", "口语直给", "不客套", "老同事", "自己人", "熟悉"} {
		if strings.Contains(buf, cue) {
			return "familiar"
		}
	}
	if strings.Contains(buf, "朋友") {
		if realmDomainKind(nil, ent.RealmID) == "life" {
			return "friend"
		}
		return "familiar"
	}
	if strings.Contains(buf, "领导") || strings.Contains(buf, "汇报") || strings.Contains(buf, "董事长") ||
		strings.Contains(buf, "总裁") || strings.Contains(buf, "拍板") || strings.Contains(buf, "分管") ||
		strings.HasSuffix(strings.TrimSpace(ent.Name), "总") {
		return "leadership"
	}
	if selfEnt != nil && len(selfEnt.Attributes) > 0 && len(ent.Attributes) > 0 {
		selfEmp := strings.TrimSpace(fmt.Sprintf("%v", selfEnt.Attributes["employer"]))
		entEmp := strings.TrimSpace(fmt.Sprintf("%v", ent.Attributes["employer"]))
		if selfEmp != "" && entEmp != "" && (strings.EqualFold(selfEmp, entEmp) || strings.Contains(entEmp, selfEmp)) {
			if strings.Contains(buf, "团队") || strings.Contains(buf, "小组") || strings.Contains(buf, "成员") || strings.Contains(buf, "运维") {
				return "team"
			}
			return "peer"
		}
	}
	if ent.Kind == "org" || strings.Contains(buf, "厂商") || strings.Contains(buf, "供应商") ||
		strings.Contains(buf, "外包") || strings.Contains(buf, "乙方") || strings.Contains(buf, "合同") ||
		strings.Contains(buf, "科技") || strings.Contains(buf, "交付方") {
		return "vendor"
	}
	if strings.Contains(buf, "团队") || strings.Contains(buf, "成员") || strings.Contains(buf, "下属") ||
		strings.Contains(buf, "研发") || strings.Contains(buf, "运维") || strings.Contains(buf, "执行") ||
		strings.Contains(buf, "跟进") {
		return "team"
	}
	switch realmDomainKind(nil, ent.RealmID) {
	case "life":
		return "friend"
	case "invest":
		return "advisor"
	default:
		return "peer"
	}
}

func audienceRoleLabel(role string) string {
	switch role {
	case "family":
		return "对家人 / 亲密伙伴"
	case "friend":
		return "对挚友 / 平时朋友"
	case "advisor":
		return "对投顾 / 专业顾问"
	case "familiar":
		return "熟人 / 口语直给"
	case "leadership":
		return "对上级 / 决策层"
	case "vendor":
		return "对厂商 / 外部合作方"
	case "team":
		return "对团队 / 执行伙伴"
	default:
		return "对跨部门平级协同"
	}
}

// DraftGhostwrite generates 3 zero-cliché owner-style communication drafts tailored to a Star Map
// counterparty's role, live reliability/open-loop signals, and active Redline Principles.
// Automatically leverages verified safe/local/masked helper LLMs via ResolveSafeHelperLLM without
// requiring AllowExternalLLM=true.
func (r *Repository) DraftGhostwrite(
	ctx context.Context,
	httpClient *http.Client,
	req GhostwriteRequest,
	imSender IMBridgeSender,
) (GhostwriteResponse, error) {
	if err := r.EnsureBootstrapped(ctx); err != nil {
		return GhostwriteResponse{}, err
	}
	intent := strings.TrimSpace(req.Intent)
	if intent == "" {
		return GhostwriteResponse{}, fmt.Errorf("请先输入你想传达的核心意图或事项")
	}
	realmID := r.ResolveRealmID(ctx, req.RealmID)
	var activeRealm *Realm
	if realms, err := r.ListRealms(ctx); err == nil {
		for i := range realms {
			if realms[i].ID == realmID {
				cp := realms[i]
				activeRealm = &cp
				break
			}
		}
	}
	domain := realmDomainKind(activeRealm, realmID)
	entities, _ := r.ListEntities(ctx, realmID)
	relations, _ := r.ListRelations(ctx, realmID)
	dna, _ := r.AnalyzeStyleDNA(ctx, realmID)

	var target *Entity
	if strings.TrimSpace(req.TargetEntityID) != "" {
		if ent, ok := resolveEntityByRefOrName(entities, req.TargetEntityID); ok {
			target = &ent
		}
	}
	if target == nil && strings.TrimSpace(req.TargetName) != "" {
		if ent, ok := resolveEntityByRefOrName(entities, req.TargetName); ok {
			target = &ent
		}
	}

	targetName := strings.TrimSpace(req.TargetName)
	if target != nil {
		targetName = target.Name
	}

	var selfEnt *Entity
	for i := range entities {
		if entities[i].IsSelf {
			cp := entities[i]
			selfEnt = &cp
			break
		}
	}

	role := normalizeToneRole(req.AudienceRole)
	if role == "" {
		if target != nil {
			role = inferEntityAudienceRole(target, relations, selfEnt)
		} else {
			switch domain {
			case "life":
				if strings.Contains(intent, "爸") || strings.Contains(intent, "妈") || strings.Contains(intent, "家人") || strings.Contains(intent, "家里") || strings.Contains(intent, "孩子") || strings.Contains(intent, "老婆") || strings.Contains(intent, "老公") {
					role = "family"
				} else if strings.Contains(intent, "医生") || strings.Contains(intent, "预约") || strings.Contains(intent, "复诊") {
					role = "advisor"
				} else {
					role = "friend"
				}
			case "invest":
				if strings.Contains(intent, "研报") || strings.Contains(intent, "券商") || strings.Contains(intent, "投顾") || strings.Contains(intent, "财报") || strings.Contains(intent, "估值") {
					role = "advisor"
				} else {
					role = "familiar"
				}
			default:
				if strings.HasSuffix(targetName, "总") || strings.Contains(intent, "汇报") || strings.Contains(intent, "请示") {
					role = "leadership"
				} else if strings.Contains(intent, "厂商") || strings.Contains(intent, "验收") || strings.Contains(intent, "合同") {
					role = "vendor"
				} else if strings.Contains(intent, "排期") || strings.Contains(intent, "排查") || strings.Contains(intent, "上线") {
					role = "team"
				} else {
					role = "peer"
				}
			}
		}
	}

	allSamples := r.loadAllVoiceSamples(ctx)
	matchedSamples := make([]VoiceSample, 0, 3)
	for _, s := range allSamples {
		if realmID != "" && s.RealmID != "" && s.RealmID != realmID {
			continue
		}
		if target != nil && s.TargetEntityID != "" && s.TargetEntityID == target.ID {
			matchedSamples = append(matchedSamples, s)
		} else if targetName != "" && s.TargetName != "" && strings.EqualFold(s.TargetName, targetName) {
			matchedSamples = append(matchedSamples, s)
		}
	}
	if len(matchedSamples) < 3 {
		seen := map[string]bool{}
		for _, s := range matchedSamples {
			seen[s.ID] = true
		}
		for _, s := range allSamples {
			if seen[s.ID] || (realmID != "" && s.RealmID != "" && s.RealmID != realmID) {
				continue
			}
			if normalizeToneRole(s.AudienceRole) == role {
				matchedSamples = append(matchedSamples, s)
				seen[s.ID] = true
				if len(matchedSamples) >= 3 {
					break
				}
			}
		}
	}
	voiceRules := make([]string, 0, 3)
	if prins, err := r.ListPrinciples(ctx, realmID, true); err == nil {
		for _, p := range prins {
			if p.Active && p.Category == "voice" {
				voiceRules = append(voiceRules, p.Title+"："+p.Statement)
				if len(voiceRules) >= 3 {
					break
				}
			}
		}
	}

	contextSignals := make([]string, 0, 5)
	if target != nil {
		if pulse, err := r.ComputeEntityPulseInRealm(ctx, realmID, target.ID); err == nil {
			if pulse.HasReliabilityEvidence {
				contextSignals = append(contextSignals, fmt.Sprintf("历史履约率 %d%%（%s）", pulse.ReliabilityScore, fallbackString(pulse.RiskTag, "正常")))
			}
			if pulse.OwedToMeCount > 0 {
				contextSignals = append(contextSignals, fmt.Sprintf("对方待交付 %d 项（逾期 %d 项）", pulse.OwedToMeCount, pulse.OverdueCount))
			}
			if pulse.IOweCount > 0 {
				contextSignals = append(contextSignals, fmt.Sprintf("我方待反馈 %d 项", pulse.IOweCount))
			}
		}
	}
	triggeredRedlines := r.matchRedlineTitles(ctx, realmID, intent+" "+targetName)
	if len(triggeredRedlines) > 0 {
		contextSignals = append(contextSignals, "关联红线："+strings.Join(triggeredRedlines, " / "))
	}

	if len(matchedSamples) > 0 {
		contextSignals = append(contextSignals, fmt.Sprintf("已加载 %d 条真实原话范本", len(matchedSamples)))
	}
	variants := buildNativeGhostwriteVariants(targetName, role, intent, req.Channel, triggeredRedlines, contextSignals)
	secChannel := "local_zero_leak"

	// Safe helper LLM polish via ResolveSafeHelperLLM: automatically enables verified local/masked
	// models without requiring AllowExternalLLM=true, while guarding unmasked external models.
	if r.store != nil {
		llmCfg, safety, blocked := ResolveSafeHelperLLM(ctx, r.store, activeRealm, intent+" "+targetName, "", "", req.AllowExternalLLM)
		if isHelperModelCallable(llmCfg) && !blocked {
			client := httpClient
			if client == nil {
				client = r.getHTTPClient()
			}
			if polished, ok := polishGhostwriteWithLLM(ctx, client, llmCfg, dna, targetName, role, intent, triggeredRedlines, matchedSamples, voiceRules, variants); ok {
				variants = polished
				secChannel = safety.Channel
			}
		}
	}

	styleNote := fmt.Sprintf("已按「%s」沟通风格生成（%s），去除冗余套话。", audienceRoleLabel(role), dna.CoreStyle)
	if len(matchedSamples) > 0 {
		styleNote += fmt.Sprintf(" 参考了 %d 条真实范本。", len(matchedSamples))
	}
	resp := GhostwriteResponse{
		OK:                true,
		TargetName:        targetName,
		InferredRole:      role,
		RoleLabel:         audienceRoleLabel(role),
		ContextSignals:    contextSignals,
		TriggeredRedlines: triggeredRedlines,
		MatchedSamples:    matchedSamples,
		Variants:          variants,
		StyleNotes:        styleNote,
		SecurityChannel:   secChannel,
		GeneratedAt:       r.nowRFC3339(),
	}

	if req.PushIM && imSender != nil && len(variants) > 0 {
		body := fmt.Sprintf("【识海拟稿 · %s】\n对象：%s（%s）\n\n① %s：\n%s\n\n② %s：\n%s",
			fallbackString(req.Channel, "IM"), fallbackString(targetName, "通用"), resp.RoleLabel,
			variants[0].Label, variants[0].Content,
			variants[minInt(1, len(variants)-1)].Label, variants[minInt(1, len(variants)-1)].Content)
		if msg, err := imSender(ctx, "", body); err == nil {
			resp.IMPushed = true
			resp.IMPushMessage = msg
		} else {
			resp.IMPushMessage = "IM 推送失败：" + err.Error()
		}
	}
	return resp, nil
}

func buildNativeGhostwriteVariants(targetName, role, intent, channel string, redlines, signals []string) []GhostwriteVariant {
	salutation := ""
	if targetName != "" {
		salutation = targetName + "，"
	}
	redlineClause := ""
	if len(redlines) > 0 {
		redlineClause = fmt.Sprintf("前提是守住「%s」这条底线，不留后续隐患。", redlines[0])
	}
	overdueNote := ""
	for _, s := range signals {
		if strings.Contains(s, "逾期") {
			overdueNote = "另外之前挂着的待交付项也麻烦一并闭环，"
			break
		}
	}

	switch role {
	case "family":
		return []GhostwriteVariant{
			{
				Tone:  "crisp",
				Label: "直接暖心版",
				Content: fmt.Sprintf("%s跟你说下「%s」的安排：我这边已经提前规划好了，到时候按舒服的节奏来就行，有啥需要调整的随时告诉我。",
					salutation, intent),
			},
			{
				Tone:  "diplomatic",
				Label: "温和商量版",
				Content: fmt.Sprintf("%s关于「%s」你最近怎么想的？不用着急，咱们挑个大家都轻松的时间定下来，怎么舒服怎么来。",
					salutation, intent),
			},
			{
				Tone:  "firm",
				Label: "贴心守界版",
				Content: fmt.Sprintf("%s「%s」这事咱们先把身体和精力放在第一位，%s太赶的安排就往后挪一挪，别累着自己。",
					salutation, intent, fallbackString(redlineClause, "别硬扛节奏，")),
			},
		}

	case "friend":
		return []GhostwriteVariant{
			{
				Tone:  "crisp",
				Label: "轻松直给版",
				Content: fmt.Sprintf("%s聊下这事：%s。你最近哪天有空，咱们直接定个时间？",
					salutation, intent),
			},
			{
				Tone:  "diplomatic",
				Label: "随和约聊版",
				Content: fmt.Sprintf("%s最近忙不忙？想到「%s」，方便的话咱们挑个轻松的时间碰一下或者语音聊聊，看你节奏来。",
					salutation, intent),
			},
			{
				Tone:  "firm",
				Label: "坦诚留界版",
				Content: fmt.Sprintf("%s实话跟你说下「%s」：我这边最近时间确实卡得比较紧，%s这回可能得按这个节奏来，回头有空咱再好好聚。",
					salutation, intent, fallbackString(redlineClause, "不想临时放鸽子，")),
			},
		}

	case "advisor":
		return []GhostwriteVariant{
			{
				Tone:  "crisp",
				Label: "核心聚焦版",
				Content: fmt.Sprintf("%s想直接请教下「%s」：麻烦重点给下核心假设、关键数据依据和最坏情况下的下行风险边界，%s方便的话今天内简短回复即可。",
					salutation, intent, redlineClause),
			},
			{
				Tone:  "diplomatic",
				Label: "深入核对版",
				Content: fmt.Sprintf("%s关于「%s」我这边做了初步梳理，想再跟您交叉验证下：除了主逻辑之外，目前最容易被忽略的反面风险是什么？您方便时帮我看下。",
					salutation, intent),
			},
			{
				Tone:  "firm",
				Label: "风控守纪版",
				Content: fmt.Sprintf("%s针对「%s」我明确下我这边的纪律边界：%s没有清晰估值/风控依据的激进建议我暂不采纳，请按保守情景给我测算对比。",
					salutation, intent, fallbackString(redlineClause, "先守回撤底线再谈收益，")),
			},
		}

	case "familiar":
		return []GhostwriteVariant{
			{
				Tone:  "crisp",
				Label: "口语直给版",
				Content: fmt.Sprintf("%s跟进一下这事：%s。有进展了发我一下，我这边好提前安排。",
					salutation, intent),
			},
			{
				Tone:  "diplomatic",
				Label: "自然商量版",
				Content: fmt.Sprintf("%s问一下，%s 这边现在咋样了？方便的话看下大概啥时候能定下来，咱们提前对一下。",
					salutation, intent),
			},
			{
				Tone:  "firm",
				Label: "直说边界版",
				Content: fmt.Sprintf("%s%s 这事咱们得提前确认清楚，%s你那边核完尽快回我个准信。",
					salutation, intent, fallbackString(redlineClause, "别到最后卡节点。")),
			},
		}

	case "leadership":
		return []GhostwriteVariant{
			{
				Tone:  "crisp",
				Label: "直接精炼版",
				Content: fmt.Sprintf("%s同步下「%s」的结论与安排：目前方案已收口，我这边准备了最小闭环先落地的执行路径，%s预计今天内把关键排期与风险边界整理成一页纸发您拍板。",
					salutation, intent, redlineClause),
			},
			{
				Tone:  "diplomatic",
				Label: "温和推进版",
				Content: fmt.Sprintf("%s向您简报下「%s」的进展：我们梳理了两套方案（A 方案保核心节点先跑通，B 方案同步补齐长期能力），%s我倾向按 A 方案先稳住交付节奏，您看方便的话今天抽 5 分钟帮我定个调？",
					salutation, intent, redlineClause),
			},
			{
				Tone:  "firm",
				Label: "底线施压版",
				Content: fmt.Sprintf("%s关于「%s」需要提前向您预警一个底线风险：按当前外部节奏直接推进存在明显隐患，%s建议先明确范围边界和止损条件，否则宁可延后切换也不带病上线。我已备好兜底预案，请您指示。",
					salutation, intent, redlineClause),
			},
		}

	case "vendor":
		return []GhostwriteVariant{
			{
				Tone:  "crisp",
				Label: "直接精炼版",
				Content: fmt.Sprintf("%s直接对齐下「%s」：请今天下班前给到明确交付排期和可验证的阶段产物，%s%s我们按结果节点核对，不看口头进度。",
					salutation, intent, overdueNote, redlineClause),
			},
			{
				Tone:  "diplomatic",
				Label: "温和推进版",
				Content: fmt.Sprintf("%s咱们尽快把「%s」这块拉齐一下：%s为了避免后面联调验收集中卡壳，麻烦今天内先给一版可跑通的阶段结果和后续精确时间表，中间有卡点提前说，我们一起清障。",
					salutation, intent, overdueNote),
			},
			{
				Tone:  "firm",
				Label: "底线施压版",
				Content: fmt.Sprintf("%s关于「%s」我把底线说在前面：%s%s如果本周内看不到达标的实测产物，后续验收与付款节点只能按合同暂停推进。请今晚前给到责任人与硬时间表。",
					salutation, intent, overdueNote, fallbackString(redlineClause, "安全和可维护性不能打折。")),
			},
		}

	case "team":
		return []GhostwriteVariant{
			{
				Tone:  "crisp",
				Label: "直接精炼版",
				Content: fmt.Sprintf("%s「%s」按最小闭环推进：先保主链路跑通和单测过门禁，%s明天中午对齐一版结果，遇到外部扯皮直接甩给我来挡。",
					salutation, intent, redlineClause),
			},
			{
				Tone:  "diplomatic",
				Label: "温和推进版",
				Content: fmt.Sprintf("%s辛苦同步下「%s」这块的节奏：优先把核心路径做稳，非核心细节可以往后排一排。%s有卡点或者需要跨部门协调的地方随时跟我说，下午咱们快速过一遍进度。",
					salutation, intent, redlineClause),
			},
			{
				Tone:  "firm",
				Label: "底线施压版",
				Content: fmt.Sprintf("%s「%s」必须把质量红线卡死：%s不接受绕过校验或临时硬编码凑活上线。今天下班前请明确风险清单与回滚预案，咱们按上线标准验收。",
					salutation, intent, fallbackString(redlineClause, "高危变更必须可回滚、有验证证据。")),
			},
		}

	default: // peer
		return []GhostwriteVariant{
			{
				Tone:  "crisp",
				Label: "直接精炼版",
				Content: fmt.Sprintf("%s同步下「%s」：建议咱们先把接口边界和各自交付物敲定，%s我这边今天给到我方输入，麻烦你们也确认下对应时间点，咱们直接推进。",
					salutation, intent, redlineClause),
			},
			{
				Tone:  "diplomatic",
				Label: "温和推进版",
				Content: fmt.Sprintf("%s关于「%s」咱们找个时间快速对齐下分工：目标是一致的，先把各自最卡的那一环打通，%s你看今天下午方便碰个 10 分钟把节点定下来吗？",
					salutation, intent, redlineClause),
			},
			{
				Tone:  "firm",
				Label: "底线施压版",
				Content: fmt.Sprintf("%s「%s」这块得把责任界面划清楚：%s非我方职责范围内的临时插队先不并入本期主线，避免互相拖垮里程碑。麻烦今天确认书面范围，我们按确认版排期执行。",
					salutation, intent, redlineClause),
			},
		}
	}
}

func polishGhostwriteWithLLM(
	ctx context.Context,
	httpClient *http.Client,
	cfg aiprovider.ResolvedModel,
	dna StyleDNAProfile,
	targetName, role, intent string,
	redlines []string,
	samples []VoiceSample,
	voiceRules []string,
	fallback []GhostwriteVariant,
) ([]GhostwriteVariant, bool) {
	var extra strings.Builder
	if len(voiceRules) > 0 {
		extra.WriteString("\n表达准则：\n- " + strings.Join(voiceRules, "\n- "))
	}
	if len(samples) > 0 {
		extra.WriteString("\n真实发过的原话范本（务必高度模仿其口吻、长度和节奏，不要官腔）：")
		for _, s := range samples {
			extra.WriteString(fmt.Sprintf("\n> [发给 %s / %s] %s", fallbackString(s.TargetName, audienceRoleLabel(s.AudienceRole)), fallbackString(s.Channel, "IM"), s.SampleText))
		}
	}
	systemPrompt := fmt.Sprintf(`你是「%s」的沟通代笔助手。核心风格：%s。%s
严格禁止出现以下套话：%s。
输出合法 JSON 数组，包含 3 个对象：[{"tone":"crisp","label":"直接精炼版","content":"..."},{"tone":"diplomatic","label":"温和推进版","content":"..."},{"tone":"firm","label":"底线守界版","content":"..."}]。每个版本控制在 30~110 字，直接可复制发送。`,
		dna.OwnerName, dna.CoreStyle, extra.String(), strings.Join(dna.ForbiddenCliches, "、"))

	userPrompt := fmt.Sprintf("对象：%s（角色：%s）\n意图：%s\n关联红线：%s",
		fallbackString(targetName, "通用"), audienceRoleLabel(role), intent, fallbackString(strings.Join(redlines, "；"), "无"))

	res, err := llmcompat.CompleteChat(ctx, httpClient, cfg.ToChatRequest(700, []llmcompat.ChatMessage{
		{Role: "system", Content: systemPrompt},
		{Role: "user", Content: userPrompt},
	}))
	if err != nil || res.Status >= 400 || strings.TrimSpace(res.Content) == "" {
		return fallback, false
	}
	cleaned := strings.TrimSpace(res.Content)
	if idx := strings.Index(cleaned, "["); idx >= 0 {
		if end := strings.LastIndex(cleaned, "]"); end > idx {
			cleaned = cleaned[idx : end+1]
		}
	}
	var parsed []GhostwriteVariant
	if err := json.Unmarshal([]byte(cleaned), &parsed); err != nil || len(parsed) < 2 {
		return fallback, false
	}
	for i := range parsed {
		parsed[i].Content = strings.TrimSpace(parsed[i].Content)
		if parsed[i].Content == "" && i < len(fallback) {
			parsed[i].Content = fallback[i].Content
		}
	}
	return parsed, true
}
