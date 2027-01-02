package noosphere

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// Semantic layer definitions matching Astrorder's single-realm 4-semantic-layer topology.
type semanticLayerDef struct {
	id       string
	label    string
	subtitle string
	accent   style.Color
}

var semanticLayers = []semanticLayerDef{
	{id: "core", label: "核心 / 目标层", subtitle: "本人 · 目标 · 节律", accent: style.Hex("#B8860B")},
	{id: "people", label: "人物 / 组织层", subtitle: "人物 · 组织协作网", accent: style.Hex("#0284C7")},
	{id: "work", label: "项目 / 事项层", subtitle: "项目 · 概念 · 场所", accent: style.Hex("#D97706")},
	{id: "infra", label: "系统 / 资产层", subtitle: "系统 · 资产底座", accent: style.Hex("#0D9488")},
}

type stratumMeta struct {
	id        string
	label     string
	subtitle  string
	y         float64
	radiusX   float64
	radiusZ   float64
	accent    style.Color
	nodeCount int
}

type layoutNode struct {
	entity     api.NoosphereEntity
	x3, y3, z3 float64
	x2, y2     float64
	degree     int
	layerID    string
	layerIdx   int
}

type stratifiedLayout struct {
	panoramic bool
	layers    []stratumMeta
	nodes     []layoutNode
	entities  []api.NoosphereEntity
	relations []api.NoosphereRelation
	selfRemap map[string]string
}

// consolidateSelfEntities unifies multiple per-realm "self" person anchors (e.g. Work / Invest / Life)
// into a single canonical central anchor in panoramic (全域) view, remapping all connected relations
// onto the primary anchor while dropping self-loops and duplicate edges.
func consolidateSelfEntities(
	entities []api.NoosphereEntity,
	relations []api.NoosphereRelation,
) ([]api.NoosphereEntity, []api.NoosphereRelation, map[string]string) {
	isSelfPerson := func(e api.NoosphereEntity) bool {
		return e.IsSelf && (e.Kind == "" || strings.EqualFold(e.Kind, "person"))
	}

	var selfIdxs []int
	for i, e := range entities {
		if isSelfPerson(e) {
			selfIdxs = append(selfIdxs, i)
		}
	}
	if len(selfIdxs) <= 1 {
		return entities, relations, nil
	}

	rawDeg := make(map[string]int, len(selfIdxs))
	for _, rel := range relations {
		rawDeg[rel.FromID]++
		rawDeg[rel.ToID]++
	}

	// Pick canonical primary self anchor: highest degree -> non-empty summary -> work realm -> importance -> ID.
	primaryIdx := selfIdxs[0]
	betterSelf := func(candIdx, bestIdx int) bool {
		a, b := entities[candIdx], entities[bestIdx]
		if rawDeg[a.ID] != rawDeg[b.ID] {
			return rawDeg[a.ID] > rawDeg[b.ID]
		}
		aSum := strings.TrimSpace(a.Summary) != ""
		bSum := strings.TrimSpace(b.Summary) != ""
		if aSum != bSum {
			return aSum
		}
		aWork := a.RealmID == "realm_work" || strings.Contains(strings.ToLower(a.RealmID), "work")
		bWork := b.RealmID == "realm_work" || strings.Contains(strings.ToLower(b.RealmID), "work")
		if aWork != bWork {
			return aWork
		}
		if a.Importance != b.Importance {
			return a.Importance > b.Importance
		}
		return a.ID < b.ID
	}
	for _, idx := range selfIdxs[1:] {
		if betterSelf(idx, primaryIdx) {
			primaryIdx = idx
		}
	}

	primary := entities[primaryIdx]
	seenTag := make(map[string]bool, len(primary.Tags))
	for _, t := range primary.Tags {
		seenTag[t] = true
	}
	seenAlias := make(map[string]bool, len(primary.Aliases))
	for _, al := range primary.Aliases {
		seenAlias[al] = true
	}

	remap := make(map[string]string, len(selfIdxs)-1)
	for _, idx := range selfIdxs {
		if idx == primaryIdx {
			continue
		}
		dup := entities[idx]
		remap[dup.ID] = primary.ID
		if strings.TrimSpace(primary.Summary) == "" && strings.TrimSpace(dup.Summary) != "" {
			primary.Summary = dup.Summary
		}
		for _, t := range dup.Tags {
			if t != "" && !seenTag[t] {
				seenTag[t] = true
				primary.Tags = append(primary.Tags, t)
			}
		}
		for _, al := range dup.Aliases {
			if al != "" && !seenAlias[al] {
				seenAlias[al] = true
				primary.Aliases = append(primary.Aliases, al)
			}
		}
	}

	mergedEntities := make([]api.NoosphereEntity, 0, len(entities)-len(remap))
	for i, e := range entities {
		if i == primaryIdx {
			mergedEntities = append(mergedEntities, primary)
			continue
		}
		if _, dropped := remap[e.ID]; dropped {
			continue
		}
		mergedEntities = append(mergedEntities, e)
	}

	type edgeKey struct {
		from  string
		to    string
		label string
	}
	seenEdge := make(map[edgeKey]int, len(relations))
	mergedRelations := make([]api.NoosphereRelation, 0, len(relations))
	for _, rel := range relations {
		if mapped, ok := remap[rel.FromID]; ok {
			rel.FromID = mapped
		}
		if mapped, ok := remap[rel.ToID]; ok {
			rel.ToID = mapped
		}
		if rel.FromID == rel.ToID {
			continue
		}
		lbl := strings.TrimSpace(rel.Label)
		if lbl == "" {
			lbl = strings.TrimSpace(rel.Rel)
		}
		k := edgeKey{from: rel.FromID, to: rel.ToID, label: strings.ToLower(lbl)}
		if existingIdx, exists := seenEdge[k]; exists {
			if rel.Weight > mergedRelations[existingIdx].Weight {
				mergedRelations[existingIdx] = rel
			}
			continue
		}
		seenEdge[k] = len(mergedRelations)
		mergedRelations = append(mergedRelations, rel)
	}

	return mergedEntities, mergedRelations, remap
}

type projectedNode struct {
	entity    api.NoosphereEntity
	lx, ly    float32 // local coordinates relative to canvas box (0,0)
	z         float64 // camera-space z (higher = closer to viewer)
	depthNorm float32 // 0=far back, 1=front
	radius    float32
	degree    int
	layerID   string
	matched   bool
	dimmed    bool
	selected  bool
	hovered   bool
}

type ambientMote struct {
	x, y, z float64
	size    float32
	alpha   float32
}

var constellationAmbientMotes = generateAmbientMotes()

func generateAmbientMotes() []ambientMote {
	s := uint32(918273645)
	rng := func() float64 {
		s = s*1664525 + 1013904223
		return float64(s) / 4294967296.0
	}
	out := make([]ambientMote, 0, 48)
	for i := 0; i < 48; i++ {
		theta := rng() * math.Pi * 2
		phi := math.Acos(2*rng() - 1)
		r := 220 + rng()*260
		out = append(out, ambientMote{
			x:     r * math.Sin(phi) * math.Cos(theta),
			y:     r * math.Cos(phi) * 0.78,
			z:     r * math.Sin(phi) * math.Sin(theta),
			size:  float32(0.8 + rng()*1.1),
			alpha: float32(0.10 + rng()*0.20),
		})
	}
	return out
}

func semanticLayerForEntity(ent api.NoosphereEntity) string {
	if ent.IsSelf || ent.Kind == "goal" || ent.Kind == "habit" {
		return "core"
	}
	if ent.Kind == "person" || ent.Kind == "org" {
		return "people"
	}
	if ent.Kind == "project" || ent.Kind == "concept" || ent.Kind == "place" {
		return "work"
	}
	return "infra"
}

func entityNodeColor(ent api.NoosphereEntity, dark bool) (core, rim style.Color) {
	if ent.IsSelf {
		if dark {
			return style.Hex("#EAB308"), style.Hex("#B8860B")
		}
		return style.Hex("#B8860B"), style.Hex("#7B5800")
	}
	switch ent.Kind {
	case "person":
		if dark {
			return style.Hex("#38BDF8"), style.Hex("#0284C7")
		}
		return style.Hex("#0284C7"), style.Hex("#0369A1")
	case "org":
		if dark {
			return style.Hex("#818CF8"), style.Hex("#4F46E5")
		}
		return style.Hex("#4F46E5"), style.Hex("#3730A3")
	case "project":
		if dark {
			return style.Hex("#FBBF24"), style.Hex("#D97706")
		}
		return style.Hex("#D97706"), style.Hex("#B45309")
	case "system":
		if dark {
			return style.Hex("#2DD4BF"), style.Hex("#0D9488")
		}
		return style.Hex("#0D9488"), style.Hex("#0F766E")
	case "asset":
		if dark {
			return style.Hex("#EAB308"), style.Hex("#A16207")
		}
		return style.Hex("#A16207"), style.Hex("#854D0E")
	case "goal":
		if dark {
			return style.Hex("#A78BFA"), style.Hex("#7C3AED")
		}
		return style.Hex("#7C3AED"), style.Hex("#6D28D9")
	case "habit":
		if dark {
			return style.Hex("#4ADE80"), style.Hex("#16A34A")
		}
		return style.Hex("#16A34A"), style.Hex("#15803D")
	case "place":
		if dark {
			return style.Hex("#22D3EE"), style.Hex("#0891B2")
		}
		return style.Hex("#0891B2"), style.Hex("#0E7490")
	default:
		if dark {
			return style.Hex("#94A3B8"), style.Hex("#64748B")
		}
		return style.Hex("#64748B"), style.Hex("#475569")
	}
}

func realmStratumColor(rm api.NoosphereRealm, idx int) style.Color {
	id := strings.ToLower(rm.ID)
	slug := strings.ToLower(rm.Slug)
	switch {
	case id == "realm_work" || slug == "work" || slug == "career":
		return style.Hex("#2563EB")
	case id == "realm_life" || slug == "life" || slug == "family":
		return style.Hex("#0D9488")
	case id == "realm_invest" || slug == "invest" || slug == "finance":
		return style.Hex("#D97706")
	}
	switch rm.Accent {
	case "cobalt":
		return style.Hex("#2563EB")
	case "teal":
		return style.Hex("#0D9488")
	case "mustard", "orange":
		return style.Hex("#D97706")
	case "indigo":
		return style.Hex("#7C3AED")
	case "slate":
		return style.Hex("#64748B")
	}
	cycle := []style.Color{
		style.Hex("#2563EB"),
		style.Hex("#0D9488"),
		style.Hex("#D97706"),
		style.Hex("#7C3AED"),
		style.Hex("#DB2777"),
	}
	return cycle[idx%len(cycle)]
}

func fnvHash32(s string) uint32 {
	var h uint32 = 2166136261
	for i := 0; i < len(s); i++ {
		h ^= uint32(s[i])
		h *= 16777619
	}
	return h
}

// Exact vertical stratum spacing matching ConstellationCosmosCanvas.tsx.
func computeLayerYs(count int) []float64 {
	switch count {
	case 0:
		return nil
	case 1:
		return []float64{0}
	case 2:
		return []float64{-116, 116}
	case 3:
		return []float64{-172, 0, 172}
	case 4:
		return []float64{-210, -70, 70, 210}
	default:
		out := make([]float64, count)
		span := 460.0
		for i := 0; i < count; i++ {
			out[i] = -span/2 + span*float64(i)/float64(count-1)
		}
		return out
	}
}

// Exact horizontal elliptical disc radii matching ConstellationCosmosCanvas.tsx.
func computeLayerEllipseRadii(nodeCount int, isCrown bool) (rx, rz float64) {
	if isCrown && nodeCount <= 4 {
		return 185, 146
	}
	rx = math.Round(math.Min(410, math.Max(205, 168+math.Sqrt(float64(max(1, nodeCount)))*35)))
	rz = math.Round(rx * 0.78)
	return rx, rz
}

func constellationCacheKey(
	entities []api.NoosphereEntity,
	relations []api.NoosphereRelation,
	realms []api.NoosphereRealm,
	activeRealmID string,
) string {
	var h uint32 = 2166136261
	mix := func(s string) {
		for i := 0; i < len(s); i++ {
			h ^= uint32(s[i])
			h *= 16777619
		}
		h ^= 0xff
		h *= 16777619
	}
	mix(activeRealmID)
	for _, rm := range realms {
		mix(rm.ID)
		mix(rm.Name)
		mix(rm.Accent)
	}
	for _, e := range entities {
		mix(e.ID)
		mix(e.RealmID)
		mix(e.Kind)
		mix(e.Name)
		if e.IsSelf {
			h ^= 1
		}
		h ^= uint32(e.Importance) * 17
		h *= 16777619
	}
	for _, rel := range relations {
		mix(rel.ID)
		mix(rel.FromID)
		mix(rel.ToID)
	}
	return fmt.Sprintf("%s|%d|%d|%d|%08x", activeRealmID, len(entities), len(relations), len(realms), h)
}

func computeStratifiedLayout(
	rawEntities []api.NoosphereEntity,
	rawRelations []api.NoosphereRelation,
	realms []api.NoosphereRealm,
	activeRealmID string,
) stratifiedLayout {
	entities, relations, selfRemap := consolidateSelfEntities(rawEntities, rawRelations)
	panoramic := activeRealmID == "" && len(realms) > 1
	degree := make(map[string]int, len(entities))
	for _, rel := range relations {
		degree[rel.FromID]++
		degree[rel.ToID]++
	}

	type bucket struct {
		id       string
		label    string
		subtitle string
		accent   style.Color
		isCrown  bool
		items    []api.NoosphereEntity
	}
	var buckets []bucket

	if panoramic {
		var selfList, otherList []api.NoosphereEntity
		for _, e := range entities {
			if e.IsSelf {
				selfList = append(selfList, e)
			} else {
				otherList = append(otherList, e)
			}
		}
		if len(selfList) > 0 {
			buckets = append(buckets, bucket{
				id:       "__self_core__",
				label:    "核心锚点",
				subtitle: "本人中心",
				accent:   style.Hex("#B8860B"),
				isCrown:  true,
				items:    selfList,
			})
		}
		byRealm := make(map[string][]api.NoosphereEntity)
		for _, e := range otherList {
			rid := e.RealmID
			if rid == "" {
				rid = "__unassigned__"
			}
			byRealm[rid] = append(byRealm[rid], e)
		}
		seen := make(map[string]bool)
		for idx, rm := range realms {
			list := byRealm[rm.ID]
			if len(list) == 0 {
				continue
			}
			seen[rm.ID] = true
			lbl := strings.TrimSpace(rm.Name)
			if lbl == "" {
				lbl = rm.ID
			} else if !strings.HasSuffix(lbl, "域") {
				lbl += "域"
			}
			buckets = append(buckets, bucket{
				id:       rm.ID,
				label:    lbl,
				subtitle: rm.Subtitle,
				accent:   realmStratumColor(rm, idx),
				items:    list,
			})
		}
		var leftoverKeys []string
		for rid := range byRealm {
			if !seen[rid] {
				leftoverKeys = append(leftoverKeys, rid)
			}
		}
		sort.Strings(leftoverKeys)
		for _, rid := range leftoverKeys {
			lbl := rid
			if rid == "__unassigned__" {
				lbl = "其他节点"
			}
			buckets = append(buckets, bucket{
				id:     rid,
				label:  lbl,
				accent: style.Hex("#64748B"),
				items:  byRealm[rid],
			})
		}
	} else {
		bySem := make(map[string][]api.NoosphereEntity)
		for _, e := range entities {
			lid := semanticLayerForEntity(e)
			bySem[lid] = append(bySem[lid], e)
		}
		for _, def := range semanticLayers {
			list := bySem[def.id]
			if len(list) == 0 {
				continue
			}
			buckets = append(buckets, bucket{
				id:       def.id,
				label:    def.label,
				subtitle: def.subtitle,
				accent:   def.accent,
				isCrown:  def.id == "core",
				items:    list,
			})
		}
	}

	ys := computeLayerYs(len(buckets))
	layers := make([]stratumMeta, len(buckets))
	layerByID := make(map[string]stratumMeta, len(buckets))
	for i, b := range buckets {
		rx, rz := computeLayerEllipseRadii(len(b.items), b.isCrown)
		m := stratumMeta{
			id:        b.id,
			label:     b.label,
			subtitle:  b.subtitle,
			y:         ys[i],
			radiusX:   rx,
			radiusZ:   rz,
			accent:    b.accent,
			nodeCount: len(b.items),
		}
		layers[i] = m
		layerByID[m.id] = m
	}

	goldenAngle := math.Pi * (3 - math.Sqrt(5))
	nodes := make([]layoutNode, 0, len(entities))

	for layerIdx, b := range buckets {
		layer := layers[layerIdx]
		sorted := append([]api.NoosphereEntity(nil), b.items...)
		sort.Slice(sorted, func(i, j int) bool {
			if sorted[i].IsSelf != sorted[j].IsSelf {
				return sorted[i].IsSelf
			}
			if b.id == "people" && sorted[i].Kind != sorted[j].Kind {
				if sorted[i].Kind == "org" {
					return true
				}
				if sorted[j].Kind == "org" {
					return false
				}
			}
			impI := sorted[i].Importance
			if impI <= 0 {
				impI = 3
			}
			impJ := sorted[j].Importance
			if impJ <= 0 {
				impJ = 3
			}
			si := float64(impI)*3 + float64(degree[sorted[i].ID])*1.6
			sj := float64(impJ)*3 + float64(degree[sorted[j].ID])*1.6
			if si != sj {
				return si > sj
			}
			return sorted[i].ID < sorted[j].ID
		})

		hasPrimarySelf := false
		for _, e := range sorted {
			if e.IsSelf {
				hasPrimarySelf = true
				break
			}
		}
		// Only the single primary IsSelf entity sits at the crown center (0, 0);
		// additional crown/self entities orbit cleanly around it so they never stack.
		orbitTotal := max(1, len(sorted)-boolToInt(hasPrimarySelf))
		orbitIdx := 0
		primaryPlaced := false

		for _, e := range sorted {
			var x3, z3 float64
			isPrimaryCenter := e.IsSelf && !primaryPlaced
			if isPrimaryCenter {
				primaryPlaced = true
				x3, z3 = 0, 0
			} else if orbitTotal == 1 && !hasPrimarySelf {
				x3, z3 = 0, 0
			} else if orbitTotal <= 6 {
				angle := float64(orbitIdx)/float64(orbitTotal)*math.Pi*2 + float64(layerIdx)*0.55 - math.Pi/6
				ratio := 0.54
				if hasPrimarySelf {
					ratio = 0.62
				}
				x3 = math.Cos(angle) * layer.radiusX * ratio
				z3 = math.Sin(angle) * layer.radiusZ * ratio
				orbitIdx++
			} else {
				// Sunflower spiral distribution across the full elliptical stratum plate
				frac := (float64(orbitIdx) + 0.5) / float64(orbitTotal)
				baseRad := 0.14
				spanRad := 0.74
				if hasPrimarySelf {
					baseRad = 0.24
					spanRad = 0.64
				}
				radial := baseRad + math.Sqrt(frac)*spanRad
				jitter := (float64(fnvHash32(e.ID)%1000)/1000.0 - 0.5) * 0.22
				theta := float64(orbitIdx)*goldenAngle + float64(layerIdx)*1.1 + jitter
				x3 = math.Cos(theta) * layer.radiusX * radial
				z3 = math.Sin(theta) * layer.radiusZ * radial
				orbitIdx++
			}

			nodes = append(nodes, layoutNode{
				entity:   e,
				x3:       x3,
				y3:       layer.y,
				z3:       z3,
				degree:   degree[e.ID],
				layerID:  layer.id,
				layerIdx: layerIdx,
			})
		}
	}

	// Planar XZ force relaxation strictly locked to each horizontal stratum (36 iterations).
	idxByID := make(map[string]int, len(nodes))
	for i := range nodes {
		idxByID[nodes[i].entity.ID] = i
	}
	fx := make([]float64, len(nodes))
	fz := make([]float64, len(nodes))
	for iter := 0; iter < 36; iter++ {
		clear(fx)
		clear(fz)

		// 1. Same-layer planar repulsion to prevent node & label crowding
		for i := 0; i < len(nodes); i++ {
			ni := &nodes[i]
			layer := layerByID[ni.layerID]
			minSep := math.Max(46, math.Min(86, (layer.radiusX*1.55)/math.Sqrt(float64(layer.nodeCount+2))))
			for j := i + 1; j < len(nodes); j++ {
				nj := &nodes[j]
				if ni.layerID != nj.layerID {
					continue
				}
				dx := ni.x3 - nj.x3
				dz := ni.z3 - nj.z3
				dist := math.Sqrt(dx*dx + dz*dz + 9)
				pairSep := minSep
				if ni.entity.IsSelf || nj.entity.IsSelf {
					pairSep = math.Max(minSep, 94)
				}
				if dist < pairSep*1.38 {
					push := ((pairSep*1.38 - dist) / pairSep) * 6.4
					nx, nz := dx/dist, dz/dist
					fx[i] += nx * push
					fz[i] += nz * push
					fx[j] -= nx * push
					fz[j] -= nz * push
				}
			}
		}

		// 2. Relation attraction (stronger within same layer, soft vertical alignment across layers)
		for _, rel := range relations {
			a, okA := idxByID[rel.FromID]
			b, okB := idxByID[rel.ToID]
			if !okA || !okB || a == b {
				continue
			}
			dx := nodes[b].x3 - nodes[a].x3
			dz := nodes[b].z3 - nodes[a].z3
			dist := math.Sqrt(dx*dx + dz*dz + 1)
			var pull float64
			if nodes[a].layerID == nodes[b].layerID {
				pull = (dist - 112) * 0.022
			} else {
				pull = math.Min(2.6, dist*0.0085)
			}
			nx, nz := dx/dist, dz/dist
			fx[a] += nx * pull
			fz[a] += nz * pull
			fx[b] -= nx * pull
			fz[b] -= nz * pull
		}

		// 3. Apply planar displacements & softly contain inside elliptical plate boundary
		for i := range nodes {
			if nodes[i].entity.IsSelf && nodes[i].x3 == 0 && nodes[i].z3 == 0 {
				continue
			}
			layer := layerByID[nodes[i].layerID]
			nodes[i].x3 += fx[i] * 0.42
			nodes[i].z3 += fz[i] * 0.42
			nodes[i].y3 = layer.y
			maxX := layer.radiusX * 0.89
			maxZ := layer.radiusZ * 0.89
			if maxX > 0 && maxZ > 0 {
				ellip := math.Hypot(nodes[i].x3/maxX, nodes[i].z3/maxZ)
				if ellip > 1 {
					nodes[i].x3 /= ellip
					nodes[i].z3 /= ellip
				}
			}
		}
	}

	// Compute clean 2D Orrery coordinates (spacious 3-tier concentric rings matching constellationLayout.ts).
	var innerRing, midRing, outerRing []int
	var nonSelfIdxs []int
	primary2DPlaced := false
	for i := range nodes {
		if nodes[i].entity.IsSelf && !primary2DPlaced {
			primary2DPlaced = true
			nodes[i].x2, nodes[i].y2 = 0, 0
		} else {
			nonSelfIdxs = append(nonSelfIdxs, i)
		}
	}
	sort.SliceStable(nonSelfIdxs, func(a, b int) bool {
		ia, ib := nodes[nonSelfIdxs[a]].entity.Importance, nodes[nonSelfIdxs[b]].entity.Importance
		if ia != ib {
			return ia > ib
		}
		return nodes[nonSelfIdxs[a]].degree > nodes[nonSelfIdxs[b]].degree
	})
	for rank, idx := range nonSelfIdxs {
		imp := nodes[idx].entity.Importance
		if imp >= 4 && len(innerRing) < 8 {
			innerRing = append(innerRing, idx)
		} else if len(midRing) < 16 && (imp >= 3 || rank < 20) {
			midRing = append(midRing, idx)
		} else {
			outerRing = append(outerRing, idx)
		}
	}
	placeRing := func(idxs []int, baseR float64, startAngle float64, stagger bool) {
		n := len(idxs)
		if n == 0 {
			return
		}
		for i, idx := range idxs {
			a := startAngle + (float64(i)/float64(n))*math.Pi*2
			eff := baseR
			if stagger && n > 12 {
				if i%2 == 0 {
					eff -= 16
				} else {
					eff += 24
				}
			}
			nodes[idx].x2 = math.Cos(a) * eff * 1.18
			nodes[idx].y2 = math.Sin(a) * eff * 0.88
		}
	}
	placeRing(innerRing, 148, -math.Pi*0.22, false)
	placeRing(midRing, 256, -math.Pi*0.58, false)
	placeRing(outerRing, 362, -math.Pi*0.14, true)

	return stratifiedLayout{
		panoramic: panoramic,
		layers:    layers,
		nodes:     nodes,
		entities:  entities,
		relations: relations,
		selfRemap: selfRemap,
	}
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

type canvasProjection struct {
	cx, cy    float32
	baseScale float64
	scale     float64
	yaw, pit  float64
	cosY      float64
	sinY      float64
	cosX      float64
	sinX      float64
	panX      float32
	panY      float32
}

func (p *Page) makeProjection(cw, ch float32, mode3D bool) canvasProjection {
	cx := cw * 0.5
	if mode3D {
		// Slightly shift center left in 3D mode so right-edge leader labels have clean breathing room
		cx = cw * 0.46
	}
	cy := ch * 0.5
	baseScale := math.Min(float64(cw)*0.92, float64(ch)*1.08) / 860.0
	if baseScale < 0.35 {
		baseScale = 0.35
	}
	zoom := float64(p.constZoom)
	if zoom <= 0 {
		zoom = 1.0
	}
	return canvasProjection{
		cx:        cx,
		cy:        cy,
		baseScale: baseScale,
		scale:     baseScale * zoom,
		yaw:       p.constYaw,
		pit:       p.constPitch,
		cosY:      math.Cos(p.constYaw),
		sinY:      math.Sin(p.constYaw),
		cosX:      math.Cos(p.constPitch),
		sinX:      math.Sin(p.constPitch),
		panX:      p.constPanX,
		panY:      p.constPanY,
	}
}

func (pr canvasProjection) project3D(x, y, z float64) (lx, ly float32, z2, persp float64) {
	x1 := x*pr.cosY - z*pr.sinY
	z1 := x*pr.sinY + z*pr.cosY

	y2 := y*pr.cosX - z1*pr.sinX
	z2 = y*pr.sinX + z1*pr.cosX

	const fov = 980.0
	persp = fov / math.Max(240.0, fov-z2)
	lx = pr.cx + pr.panX + float32(x1*persp*pr.scale)
	ly = pr.cy + pr.panY + float32(y2*persp*pr.scale)
	return lx, ly, z2, persp
}

func truncateVisualUnits(s string, maxUnits float64) string {
	var b strings.Builder
	u := 0.0
	for _, r := range s {
		step := 1.0
		if r <= 0x7e && !unicode.Is(unicode.Han, r) {
			step = 0.56
		}
		if u+step > maxUnits {
			b.WriteRune('…')
			return b.String()
		}
		b.WriteRune(r)
		u += step
	}
	return b.String()
}

func estimateLabelWidth(s string, fontSize float32) float32 {
	units := float32(0)
	for _, r := range s {
		if r <= 0x7e {
			units += 0.58
		} else {
			units += 1.02
		}
	}
	return units * fontSize
}

func (p *Page) cachedStratifiedLayout(snap pageSnapshot) stratifiedLayout {
	key := constellationCacheKey(snap.overview.Entities, snap.overview.Relations, snap.overview.Realms, snap.activeRealmID)
	if key != p.constLayoutKey {
		p.constLayout = computeStratifiedLayout(snap.overview.Entities, snap.overview.Relations, snap.overview.Realms, snap.activeRealmID)
		p.constLayoutKey = key
	}
	return p.constLayout
}

func drawCanvasText(painter *ui.Painter, x, y float32, text string, size float32, col style.Color) {
	if text == "" {
		return
	}
	l := painter.ShapeText(text, style.FontSize(size), 0)
	painter.Text(l, x, y, col)
}

func (p *Page) renderConstellationTab(pal theme.Palette, snap pageSnapshot) {
	layout := p.cachedStratifiedLayout(snap)
	if mapped, ok := layout.selfRemap[p.constSelectedID]; ok && mapped != "" {
		p.constSelectedID = mapped
	}
	if mapped, ok := layout.selfRemap[p.constHoveredID]; ok && mapped != "" {
		p.constHoveredID = mapped
	}

	if p.constZoom <= 0 {
		p.constZoom = 1.0
	}

	showInspector := p.constSelectedID != "" || p.constInspectorOpen

	ui.Column().
		Key("noosphere-constellation-root").
		Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).
		Children(func() {
			p.renderConstellationToolbar(pal, snap, layout)

			if p.showAddEntity {
				p.renderAddEntityBar(pal, snap)
			}
			if p.showAddRelation {
				p.renderAddRelationBar(pal, snap, layout)
			}

			ui.Row().
				Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).
				Children(func() {
					p.renderConstellationCanvas(pal, snap, layout)

					if showInspector {
						p.renderConstellationInspector(pal, snap, layout)
					}
				})
		})
}

func (p *Page) renderConstellationToolbar(pal theme.Palette, snap pageSnapshot, layout stratifiedLayout) {
	ui.Row().
		Key("constellation-toolbar").
		Style(style.Width(style.Fill), style.Padding(8, 14), style.Gap(8), style.Background(pal.SidebarBg), style.BorderColor(pal.Border), style.Align(style.Center), style.Wrap(true), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			// Concise search input that never truncates inside 180px
			braunInput(pal, "const-search-in", p.textSig(sigConstSearch), "搜索节点或关系…").Style(style.Width(180))

			// 3D Stratified / 2D Orrery segmented toggle
			ui.Row().Style(style.Padding(2, 2), style.Gap(2), style.Radius(7), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.NoShrink(true)).Children(func() {
				b3d := braunFilterPill(pal, "const-mode-3d", "3D 分层", p.constView3D)
				b3d.OnClick(func() {
					p.constView3D = true
					p.bump()
				})
				b2d := braunFilterPill(pal, "const-mode-2d", "平面 2D", !p.constView3D)
				b2d.OnClick(func() {
					p.constView3D = false
					p.bump()
				})
			})

			// Layer toggle chips
			for _, layer := range layout.layers {
				layer := layer
				lid := layer.id
				visible := !p.constHiddenLayer[lid]
				chipAttrs := []style.Attr{
					style.Height(25),
					style.Padding(0, 8),
					style.Gap(5),
					style.Radius(7),
					style.Align(style.Center),
					style.Cursor(style.CursorPointer),
					style.NoShrink(true),
					style.BorderWidth(1),
				}
				if visible {
					chipAttrs = append(chipAttrs, style.Background(pal.CardBg), style.BorderColor(layer.accent.Alpha(0.65)))
				} else {
					chipAttrs = append(chipAttrs, style.Background(pal.WellBg), style.BorderColor(pal.Border))
				}
				chip := ui.ButtonBase().Key("const-layer-" + lid).Style(chipAttrs...).Label("图层 · " + layer.label)
				chip.Children(func() {
					dotCol := pal.Subtle
					txtCol := pal.Subtle
					if visible {
						dotCol = layer.accent
						txtCol = pal.Ink
					}
					theme.StatusDot(dotCol, 6)
					ui.Textf("%s (%d)", layer.label, layer.nodeCount).Style(style.FontSize(11), style.FontWeight(550), style.TextColor(txtCol), style.SingleLine(true))
				})
				chip.OnClick(func() {
					p.constHiddenLayer[lid] = visible
					p.bump()
				})
			}

			ui.Box().Style(style.Grow(1))

			// Zoom & Reset controls
			ui.Row().Style(style.Gap(4), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				zOut := braunBtn(pal, "const-zoom-out", "zoom-out", "", toneNeutral, 26).Label("缩小画布")
				zOut.OnClick(func() {
					p.setConstZoom(p.constZoom - 0.15)
					p.bump()
				})
				braunMonoBadge(fmt.Sprintf("%.0f%%", p.constZoom*100), pal.Ink, pal.WellBg)
				zIn := braunBtn(pal, "const-zoom-in", "zoom-in", "", toneNeutral, 26).Label("放大画布")
				zIn.OnClick(func() {
					p.setConstZoom(p.constZoom + 0.15)
					p.bump()
				})
				resetBtn := braunBtn(pal, "const-reset-view", "refresh", "重置视图", toneNeutral, 26)
				resetBtn.OnClick(func() {
					p.constPanX = 0
					p.constPanY = 0
					p.constZoom = 1.0
					p.constYaw = 0.24
					p.constPitch = -0.34
					p.bump()
				})
			})

			// Decision Journal jump (matching OrreryConstellation.tsx)
			dueDecs := len(snap.decisions.Due)
			decLbl := "决策回访"
			decTone := toneNeutral
			if dueDecs > 0 {
				decLbl = fmt.Sprintf("决策回访 (%d)", dueDecs)
				decTone = toneAccentSoft
			}
			braunBtn(pal, "const-decisions-jump", "history", decLbl, decTone, 26).OnClick(func() {
				p.councilSubMode = "decisions"
				p.bump()
				p.SetTab(state.NoosphereTabCouncil)
			})

			// Optional Inspector List drawer toggle
			inspTone := toneNeutral
			if p.constInspectorOpen || p.constSelectedID != "" {
				inspTone = toneAccentSoft
			}
			inspBtn := braunBtn(pal, "const-inspector-toggle", "layers", "节点列表", inspTone, 26)
			inspBtn.OnClick(func() {
				if p.constSelectedID != "" && !p.constInspectorOpen {
					p.constSelectedID = ""
				} else {
					p.constInspectorOpen = !p.constInspectorOpen
					if !p.constInspectorOpen {
						p.constSelectedID = ""
					}
				}
				p.bump()
			})

			// Quick Add Entity & Add Relation triggers
			addEnt := braunBtn(pal, "const-add-ent-toggle", "plus", "新建节点", toneAccentSoft, 26)
			addEnt.OnClick(func() {
				p.showAddEntity = !p.showAddEntity
				if p.showAddEntity {
					p.showAddRelation = false
				}
				p.bump()
			})
			addRel := braunBtn(pal, "const-add-rel-toggle", "git-branch", "添加连线", toneNeutral, 26)
			addRel.OnClick(func() {
				p.showAddRelation = !p.showAddRelation
				if p.showAddRelation {
					p.showAddEntity = false
					if p.newRelFromID == "" && p.constSelectedID != "" {
						p.newRelFromID = p.constSelectedID
					}
					if p.newRelFromID == "" && len(layout.entities) > 0 {
						p.newRelFromID = layout.entities[0].ID
					}
				}
				p.bump()
			})
		})
}

func (p *Page) setConstZoom(z float32) {
	if z < 0.45 {
		z = 0.45
	}
	if z > 2.6 {
		z = 2.6
	}
	p.constZoom = z
}

func (p *Page) renderAddEntityBar(pal theme.Palette, snap pageSnapshot) {
	submitEntity := func() {
		name := strings.TrimSpace(p.textVal(sigNewEntName))
		if name != "" {
			p.upsertEntity(api.NoosphereEntity{
				RealmID:    snap.activeRealmID,
				Name:       name,
				Kind:       p.newEntKind,
				Summary:    strings.TrimSpace(p.textVal(sigNewEntSummary)),
				Importance: 4,
			})
		}
	}
	ui.Row().
		Key("const-add-entity-bar").
		Style(style.Width(style.Fill), style.Padding(10, 16), style.Gap(8), style.Background(pal.CardActive), style.BorderColor(pal.Border), style.Align(style.Center), style.Wrap(true), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			braunBadge("新建实体", pal.Orange, pal.OrangeSoft)
			braunInput(pal, "new-ent-name", p.textSig(sigNewEntName), "实体名称（如：Astrorder）").OnSubmit(submitEntity).Style(style.Width(180))
			for _, k := range []string{"project", "person", "org", "system", "goal", "asset"} {
				k := k
				chip := braunFilterPill(pal, "new-ent-kind-"+k, entityKindLabel(k), p.newEntKind == k)
				chip.OnClick(func() {
					p.newEntKind = k
					p.bump()
				})
			}
			braunInput(pal, "new-ent-summary", p.textSig(sigNewEntSummary), "简介（可选）").Style(style.Grow(1), style.MinWidth(140))
			braunBtn(pal, "new-ent-submit", "check", "创建实体", tonePrimary, 28).OnClick(submitEntity)
		})
}

func (p *Page) renderAddRelationBar(pal theme.Palette, snap pageSnapshot, layout stratifiedLayout) {
	entityName := func(id string) string {
		for _, e := range layout.entities {
			if e.ID == id {
				return e.Name
			}
		}
		if id == "" {
			return "选择节点"
		}
		return id
	}
	entityByID := func(id string) (api.NoosphereEntity, bool) {
		for _, e := range layout.entities {
			if e.ID == id {
				return e, true
			}
		}
		return api.NoosphereEntity{}, false
	}
	resolveTargetRealm := func(fromID, toID string) string {
		if snap.activeRealmID != "" {
			return snap.activeRealmID
		}
		if strings.TrimSpace(p.newRelRealmID) != "" {
			return strings.TrimSpace(p.newRelRealmID)
		}
		fromEnt, hasFrom := entityByID(fromID)
		toEnt, hasTo := entityByID(toID)
		if hasFrom && hasTo {
			if !fromEnt.IsSelf && !toEnt.IsSelf && fromEnt.RealmID != "" && fromEnt.RealmID == toEnt.RealmID {
				return fromEnt.RealmID
			}
			if fromEnt.IsSelf && !toEnt.IsSelf && toEnt.RealmID != "" {
				return toEnt.RealmID
			}
			if toEnt.IsSelf && !fromEnt.IsSelf && fromEnt.RealmID != "" {
				return fromEnt.RealmID
			}
			if fromEnt.RealmID != "" {
				return fromEnt.RealmID
			}
			if toEnt.RealmID != "" {
				return toEnt.RealmID
			}
		}
		if len(snap.overview.Realms) > 0 {
			return snap.overview.Realms[0].ID
		}
		return ""
	}
	resolveSelfEndpointForRealm := func(id, targetRealmID string) string {
		if targetRealmID == "" {
			return id
		}
		ent, ok := entityByID(id)
		if !ok || !ent.IsSelf || ent.RealmID == targetRealmID {
			return id
		}
		for _, raw := range snap.overview.Entities {
			if raw.IsSelf && raw.RealmID == targetRealmID {
				return raw.ID
			}
		}
		return id
	}
	effectiveRealmID := resolveTargetRealm(p.newRelFromID, p.newRelToID)
	submitRelation := func() {
		fromID := strings.TrimSpace(p.newRelFromID)
		toID := strings.TrimSpace(p.newRelToID)
		if fromID != "" && toID != "" && fromID != toID {
			lbl := strings.TrimSpace(p.textVal(sigNewRelLabel))
			if lbl == "" {
				lbl = "关联"
			}
			targetRealm := resolveTargetRealm(fromID, toID)
			resolvedFrom := resolveSelfEndpointForRealm(fromID, targetRealm)
			resolvedTo := resolveSelfEndpointForRealm(toID, targetRealm)
			p.upsertRelation(api.NoosphereRelation{
				RealmID: targetRealm,
				FromID:  resolvedFrom,
				ToID:    resolvedTo,
				Rel:     lbl,
				Label:   lbl,
				Weight:  3,
			})
		}
	}

	ui.Row().
		Key("const-add-rel-bar").
		Style(style.Width(style.Fill), style.Padding(10, 16), style.Gap(8), style.Background(pal.CardActive), style.BorderColor(pal.Border), style.Align(style.Center), style.Wrap(true), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			braunBadge("新建关系", pal.Blue, pal.BlueSoft)

			if snap.activeRealmID == "" && len(snap.overview.Realms) > 0 {
				realmLbl := realmDisplayName(snap.overview.Realms, effectiveRealmID)
				if realmLbl == "" {
					realmLbl = "选择归属域"
				}
				realmBtn := braunBtn(pal, "new-rel-realm", "", "归属域: "+realmLbl, toneNeutral, 28)
				realmBtn.PopoverMenuButton(func(m *ui.Menu) {
					for _, rm := range snap.overview.Realms {
						rm := rm
						m.Item(rm.Name).Radio(effectiveRealmID == rm.ID).OnClick(func() {
							p.newRelRealmID = rm.ID
							p.bump()
						})
					}
				}, popoverMenuOpts(pal))
			}

			fromBtn := braunBtn(pal, "new-rel-from", "", "起点: "+entityName(p.newRelFromID), toneNeutral, 28)
			fromBtn.PopoverMenuButton(func(m *ui.Menu) {
				for _, e := range layout.entities {
					eid := e.ID
					m.Item(e.Name).Radio(p.newRelFromID == eid).OnClick(func() {
						p.newRelFromID = eid
						p.bump()
					})
				}
			}, popoverMenuOpts(pal))

			braunInput(pal, "new-rel-label", p.textSig(sigNewRelLabel), "关系标签（如：负责 / 协作）").OnSubmit(submitRelation).Style(style.Width(160))

			toBtn := braunBtn(pal, "new-rel-to", "", "终点: "+entityName(p.newRelToID), toneNeutral, 28)
			toBtn.PopoverMenuButton(func(m *ui.Menu) {
				for _, e := range layout.entities {
					eid := e.ID
					m.Item(e.Name).Radio(p.newRelToID == eid).OnClick(func() {
						p.newRelToID = eid
						p.bump()
					})
				}
			}, popoverMenuOpts(pal))

			braunBtn(pal, "new-rel-submit", "check", "建立连线", tonePrimary, 28).OnClick(submitRelation)
		})
}

func (p *Page) renderConstellationCanvas(
	pal theme.Palette,
	snap pageSnapshot,
	layout stratifiedLayout,
) {
	// Pure Gallery White / Deep Obsidian paper backdrop matching ConstellationCosmosCanvas.tsx
	canvasBg := style.Hex("#FFFFFF")
	if pal.Dark {
		canvasBg = style.Hex("#0F1115")
	}

	initCursor := style.CursorGrab
	if p.constDragActive {
		initCursor = style.CursorGrabbing
	} else if p.constHoveredID != "" {
		initCursor = style.CursorPointer
	}
	cursorSig := ui.NewSignal(initCursor)
	searchSig := p.textSig(sigConstSearch)

	canvas := ui.Box().
		Key("constellation-gpu-canvas").
		Style(
			style.Grow(1),
			style.Height(style.Fill),
			style.MinWidth(260),
			style.MinHeight(320),
			style.Background(canvasBg),
			style.Overflow(style.Clip),
			style.Cursor(cursorSig),
		).
		Role(ui.RoleRegion).
		Label("分层脉络画布")

	// Repaint canvas when search query changes without remounting the search input.
	ui.Effect(func() {
		_ = searchSig.Get()
		canvas.Repaint()
	})

	// Natural 3D orbit on left-drag (matching Web ConstellationCosmosCanvas.tsx);
	// Shift+drag / middle-drag / right-drag pans; 2D mode pans on left-drag.
	canvas.OnPinch(func(ev ui.Pinch) {
		if ev.Scale > 0 && ev.Scale != 1 {
			p.setConstZoom(p.constZoom * ev.Scale)
			canvas.Repaint()
			p.bump()
		}
	})

	canvas.OnScroll(func(ev ui.ScrollEvent) bool {
		if ev.DY != 0 {
			step := float32(0.14)
			if ev.DY > 0 {
				step = -step
			}
			p.setConstZoom(p.constZoom + step)
			canvas.Repaint()
			p.bump()
			return true
		}
		return false
	})

	canvas.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button == 0 || ev.Button == 1 || ev.Button == 2 {
				p.constDragActive = true
				p.constDragMoved = false
				p.constDragPan = !p.constView3D || ev.Button == 1 || ev.Button == 2 || (ev.Mods&ui.Shift) != 0
				p.constDragStartX = ev.X
				p.constDragStartY = ev.Y
				p.constDragLastX = ev.X
				p.constDragLastY = ev.Y
				cursorSig.Set(style.CursorGrabbing)
				canvas.Repaint()
			}
		case ui.PointerMove:
			if p.constDragActive {
				dx := ev.X - p.constDragLastX
				dy := ev.Y - p.constDragLastY
				p.constDragLastX = ev.X
				p.constDragLastY = ev.Y
				if math.Hypot(float64(ev.X-p.constDragStartX), float64(ev.Y-p.constDragStartY)) > 4 {
					p.constDragMoved = true
				}
				if p.constDragMoved {
					if !p.constDragPan && p.constView3D {
						p.constYaw += float64(dx) * 0.0068
						p.constPitch += float64(dy) * 0.0056
						if p.constPitch < -1.12 {
							p.constPitch = -1.12
						}
						if p.constPitch > 1.12 {
							p.constPitch = 1.12
						}
					} else {
						p.constPanX += dx
						p.constPanY += dy
					}
					canvas.Repaint()
				}
			}
		case ui.PointerRelease, ui.PointerCancel:
			wasDrag := p.constDragActive
			moved := p.constDragMoved
			p.constDragActive = false
			p.constDragMoved = false
			p.constDragPan = false
			if p.constHoveredID != "" {
				cursorSig.Set(style.CursorPointer)
			} else {
				cursorSig.Set(style.CursorGrab)
			}
			if ev.Kind == ui.PointerRelease && wasDrag && !moved {
				if hitID := p.hitTestNode(ev.X, ev.Y); hitID != "" {
					p.selectConstellationNode(hitID, layout.entities)
					p.bump()
					return
				} else if p.constSelectedID != "" {
					p.constSelectedID = ""
					p.bump()
					return
				}
			}
			canvas.Repaint()
		}
	})

	canvas.OnPointerMove(func(x, y float32) {
		if p.constDragActive {
			return
		}
		if nextHov := p.hitTestNode(x, y); nextHov != p.constHoveredID {
			p.constHoveredID = nextHov
			if nextHov != "" {
				cursorSig.Set(style.CursorPointer)
			} else {
				cursorSig.Set(style.CursorGrab)
			}
			canvas.Repaint()
		}
	})

	canvas.OnHover(func(in bool) {
		if !in && !p.constDragActive && p.constHoveredID != "" {
			p.constHoveredID = ""
			cursorSig.Set(style.CursorGrab)
			canvas.Repaint()
		}
	})

	canvas.Draw(func(painter *ui.Painter, r ui.Rect) {
		if r.W <= 0 || r.H <= 0 {
			return
		}
		p.constLastRect = r
		proj := p.makeProjection(r.W, r.H, p.constView3D)
		searchQ := strings.ToLower(strings.TrimSpace(searchSig.Peek()))

		focusID := p.constSelectedID
		if focusID == "" {
			focusID = p.constHoveredID
		}
		spotlightNodes := make(map[string]bool)
		spotlightEdges := make(map[string]bool)
		if focusID != "" {
			spotlightNodes[focusID] = true
			for _, rel := range layout.relations {
				if rel.FromID == focusID || rel.ToID == focusID {
					spotlightEdges[rel.ID] = true
					spotlightNodes[rel.FromID] = true
					spotlightNodes[rel.ToID] = true
				}
			}
		}

		// Collect visible layers & determine highlighted strata when a node is focused
		visibleLayers := make([]stratumMeta, 0, len(layout.layers))
		layerAccentByID := make(map[string]style.Color, len(layout.layers))
		for _, layer := range layout.layers {
			layerAccentByID[layer.id] = layer.accent
			if !p.constHiddenLayer[layer.id] {
				visibleLayers = append(visibleLayers, layer)
			}
		}
		highlightedLayers := make(map[string]bool)
		if focusID != "" {
			for _, n := range layout.nodes {
				if n.entity.ID == focusID || spotlightNodes[n.entity.ID] {
					highlightedLayers[n.layerID] = true
				}
			}
		}

		// 1. Atmospheric depth motes + vertical plumb spine + 3D architectural glass strata plates
		if p.constView3D {
			moteProj := proj
			moteProj.yaw = p.constYaw * 0.85
			moteProj.pit = p.constPitch * 0.85
			moteProj.cosY, moteProj.sinY = math.Cos(moteProj.yaw), math.Sin(moteProj.yaw)
			moteProj.cosX, moteProj.sinX = math.Cos(moteProj.pit), math.Sin(moteProj.pit)
			moteBaseCol := style.Hex("#94A3B8")
			if pal.Dark {
				moteBaseCol = style.Hex("#94C4F5")
			}
			for _, d := range constellationAmbientMotes {
				lx, ly, z2, persp := moteProj.project3D(d.x, d.y, d.z)
				depthA := float32(math.Max(0.05, math.Min(1.0, (z2+420.0)/840.0)))
				rad := float32(math.Max(0.7, float64(d.size)*persp))
				painter.Fill(
					ui.Rect{X: r.X + lx - rad, Y: r.Y + ly - rad, W: rad * 2, H: rad * 2},
					moteBaseCol.Alpha(d.alpha*depthA*0.42),
					rad,
				)
			}

			// Central dashed vertical plumb spine threading through all strata centers
			if len(visibleLayers) > 1 {
				topX, topY, _, _ := proj.project3D(0, visibleLayers[0].y, 0)
				botX, botY, _, _ := proj.project3D(0, visibleLayers[len(visibleLayers)-1].y, 0)
				spineCol := style.RGBA(100, 116, 139, 0.16)
				if pal.Dark {
					spineCol = style.RGBA(148, 163, 184, 0.16)
				}
				drawDashedLine(painter, r.X+topX, r.Y+topY, r.X+botX, r.Y+botY, 4, 6, 0.9, spineCol)
			}

			// Draw strata back-to-front relative to camera pitch
			if p.constPitch <= 0 {
				for i := len(visibleLayers) - 1; i >= 0; i-- {
					drawStratifiedLayerPlate(painter, r, proj, visibleLayers[i], pal.Dark, highlightedLayers[visibleLayers[i].id])
				}
			} else {
				for i := 0; i < len(visibleLayers); i++ {
					drawStratifiedLayerPlate(painter, r, proj, visibleLayers[i], pal.Dark, highlightedLayers[visibleLayers[i].id])
				}
			}
		} else {
			// 2D Planar Mode: subtle coordinate crosshairs + concentric rings
			cx := r.X + proj.cx + proj.panX
			cy := r.Y + proj.cy + proj.panY
			axisCol := style.RGBA(0, 0, 0, 0.045)
			if pal.Dark {
				axisCol = style.RGBA(255, 255, 255, 0.05)
			}
			painter.Line(cx, r.Y+20, cx, r.Y+r.H-20, 1, axisCol)
			painter.Line(r.X+20, cy, r.X+r.W-20, cy, 1, axisCol)

			for idx, baseR := range []float64{148, 256, 362} {
				rx := float32(baseR * 1.18 * proj.scale * 0.94)
				ry := float32(baseR * 0.88 * proj.scale * 0.94)
				ringCol := style.RGBA(116, 108, 94, 0.16)
				if pal.Dark {
					ringCol = style.RGBA(148, 194, 245, 0.14)
				}
				if idx == 1 {
					ringCol = style.RGBA(196, 128, 48, 0.18)
					if pal.Dark {
						ringCol = style.RGBA(251, 191, 36, 0.16)
					}
					drawDashedEllipse(painter, cx, cy, rx, ry, 64, 0.9, ringCol)
				} else {
					painter.StrokePath(ellipsePath(cx, cy, rx, ry, 72), 0.9, ringCol)
				}
			}
		}

		// 2. Project all visible nodes
		projected := make([]projectedNode, 0, len(layout.nodes))
		projByID := make(map[string]projectedNode, len(layout.nodes))
		zoomRadFactor := math.Min(1.24, math.Max(0.76, float64(p.constZoom)*0.9+0.1))

		for _, n := range layout.nodes {
			if p.constHiddenLayer[n.layerID] {
				continue
			}
			var lx, ly float32
			var z2, persp float64
			if p.constView3D {
				lx, ly, z2, persp = proj.project3D(n.x3, n.y3, n.z3)
			} else {
				lx = proj.cx + proj.panX + float32(n.x2*proj.scale*0.94)
				ly = proj.cy + proj.panY + float32(n.y2*proj.scale*0.94)
				if n.entity.IsSelf {
					z2 = 120
				} else {
					z2 = 40
				}
				persp = 1.0
			}

			depthNorm := float32(math.Max(0, math.Min(1, (z2+420.0)/840.0)))
			imp := n.entity.Importance
			if imp <= 0 {
				imp = 3
			}
			// Delicate mineral pearl sizing matching ConstellationCosmosCanvas.tsx (6px..10.5px, self 13.5px)
			baseR := 4.8 + float64(imp)*0.9 + math.Min(2.2, float64(n.degree)*0.25)
			if n.entity.IsSelf {
				baseR = 13.5
			}
			rad := float32(math.Max(4.8, baseR*persp*zoomRadFactor))

			matched := searchQ == "" || entityMatchesSearch(n.entity, searchQ)
			dimmed := (searchQ != "" && !matched) || (focusID != "" && !spotlightNodes[n.entity.ID])
			pn := projectedNode{
				entity:    n.entity,
				lx:        lx,
				ly:        ly,
				z:         z2,
				depthNorm: depthNorm,
				radius:    rad,
				degree:    n.degree,
				layerID:   n.layerID,
				matched:   matched,
				dimmed:    dimmed,
				selected:  n.entity.ID == p.constSelectedID,
				hovered:   n.entity.ID == p.constHoveredID,
			}
			projected = append(projected, pn)
			projByID[n.entity.ID] = pn
		}

		// Sort back-to-front (smaller camera z = farther back -> draw first; higher z = closer -> draw last)
		sort.SliceStable(projected, func(i, j int) bool {
			return projected[i].z < projected[j].z
		})
		p.constProjected = projected

		// 3. Delicate Stratified Inter-Layer & Intra-Layer Curved Filaments
		type edgeLabelItem struct {
			x, y  float32
			text  string
			color style.Color
		}
		var activeEdgeLabels []edgeLabelItem

		for i, rel := range layout.relations {
			fromN, okF := projByID[rel.FromID]
			toN, okT := projByID[rel.ToID]
			if !okF || !okT {
				continue
			}

			isCross := p.constView3D && fromN.layerID != toN.layerID
			isActive := focusID != "" && spotlightEdges[rel.ID]
			avgDepth := (fromN.depthNorm + toN.depthNorm) * 0.5

			var opacity float32
			switch {
			case focusID != "":
				if isActive {
					opacity = 0.86
				} else {
					opacity = 0.05
				}
			case searchQ != "":
				if fromN.matched || toN.matched {
					opacity = 0.55
				} else {
					opacity = 0.05
				}
			case isCross:
				if pal.Dark {
					opacity = 0.18 + avgDepth*0.18
				} else {
					opacity = 0.16 + avgDepth*0.14
				}
			default:
				if pal.Dark {
					opacity = 0.13 + avgDepth*0.14
				} else {
					opacity = 0.12 + avgDepth*0.12
				}
			}
			if opacity <= 0.03 {
				continue
			}

			x1, y1 := r.X+fromN.lx, r.Y+fromN.ly
			x2, y2 := r.X+toN.lx, r.Y+toN.ly
			dx, dy := x2-x1, y2-y1
			dist := float32(math.Hypot(float64(dx), float64(dy)))
			if dist < 1 {
				continue
			}
			mx, my := (x1+x2)*0.5, (y1+y2)*0.5
			var ctrlX, ctrlY float32
			if isCross {
				bend := float32(math.Min(26, float64(dist)*0.08))
				if x1 > x2 {
					bend = -bend
				}
				ctrlX = mx + bend*0.45
				ctrlY = my - float32(math.Abs(float64(bend)))*0.25
			} else {
				bend := float32(math.Min(18, float64(dist)*0.075))
				if i%2 == 1 {
					bend = -bend
				}
				ctrlX = mx - (dy/dist)*bend
				ctrlY = my + (dx/dist)*bend
			}

			var edgePath ui.Path
			edgePath.MoveTo(x1, y1).QuadTo(ctrlX, ctrlY, x2, y2)

			var edgeCol style.Color
			var edgeW float32
			switch {
			case isActive:
				if pal.Dark {
					edgeCol = style.Hex("#FACC15").Alpha(opacity)
				} else {
					edgeCol = style.Hex("#B8860B").Alpha(opacity)
				}
				edgeW = 1.4
			case isCross:
				srcAcc := layerAccentByID[fromN.layerID]
				if srcAcc == (style.Color{}) {
					srcAcc = style.Hex("#64748B")
				}
				mult := float32(0.58)
				if pal.Dark {
					mult = 0.72
				}
				edgeCol = srcAcc.Alpha(opacity * mult)
				edgeW = 0.85
			default:
				if pal.Dark {
					edgeCol = style.RGBA(148, 163, 184, 0.38*opacity/0.25)
				} else {
					edgeCol = style.RGBA(100, 116, 139, 0.34*opacity/0.25)
				}
				edgeW = 0.72
			}
			painter.StrokePath(&edgePath, edgeW, edgeCol)

			if isActive {
				lbl := strings.TrimSpace(rel.Label)
				if lbl == "" {
					lbl = rel.Rel
				}
				if lbl != "" {
					lx := 0.25*x1 + 0.5*ctrlX + 0.25*x2
					ly := 0.25*y1 + 0.5*ctrlY + 0.25*y2
					txtCol := style.Hex("#111111")
					if pal.Dark {
						txtCol = style.Hex("#F4F4F4")
					}
					activeEdgeLabels = append(activeEdgeLabels, edgeLabelItem{
						x:     lx,
						y:     ly,
						text:  truncateRunes(lbl, 9),
						color: txtCol,
					})
				}
			}
		}

		// 4. Draw Refined Mineral Pearl Nodes Back-to-Front
		for _, pn := range projected {
			drawPearlNode(painter, r, pn, pal.Dark, p.constView3D, searchQ != "" && pn.matched)
		}

		// 5. Crisp Relation Pills on Active Focused Filaments
		if len(activeEdgeLabels) > 0 {
			pillBg := style.RGBA(255, 254, 251, 0.92)
			pillBorder := style.RGBA(120, 114, 102, 0.24)
			if pal.Dark {
				pillBg = style.RGBA(15, 21, 34, 0.88)
				pillBorder = style.RGBA(148, 194, 245, 0.24)
			}
			maxPills := min(16, len(activeEdgeLabels))
			for _, el := range activeEdgeLabels[:maxPills] {
				tw := estimateLabelWidth(el.text, 10.5) + 14
				box := ui.Rect{X: el.x - tw/2, Y: el.y - 9.5, W: tw, H: 19}
				painter.Fill(box, pillBg, 9.5)
				painter.Border(box, pillBorder, 1, 9.5)
				drawCanvasText(painter, el.x-tw/2+7, el.y-6.5, el.text, 10.5, el.color)
			}
		}

		// 6. Priority-Sorted Anti-Overlap Editorial Typography (matching ConstellationCosmosCanvas.tsx)
		labelCandidates := append([]projectedNode(nil), projected...)
		sort.SliceStable(labelCandidates, func(i, j int) bool {
			pri := func(a projectedNode) float64 {
				score := float64(a.entity.Importance)*40 + float64(a.depthNorm)*80
				if a.entity.IsSelf {
					score += 1000
				}
				if a.selected {
					score += 900
				}
				if a.hovered {
					score += 850
				}
				if searchQ != "" && a.matched {
					score += 750
				}
				if !a.dimmed && focusID != "" {
					score += 500
				}
				return score
			}
			return pri(labelCandidates[i]) > pri(labelCandidates[j])
		})

		type labelBox struct{ x1, y1, x2, y2 float32 }
		placedBoxes := make([]labelBox, 0, 32)
		backdropBg := style.RGBA(255, 255, 255, 0.86)
		if pal.Dark {
			backdropBg = style.RGBA(15, 17, 21, 0.84)
		}

		for _, pn := range labelCandidates {
			if pn.dimmed {
				continue
			}
			forceShow := pn.entity.IsSelf || pn.selected || pn.hovered || (searchQ != "" && pn.matched) || focusID != ""
			fontSize := float32(10.5) + pn.depthNorm*1.2
			maxUnits := 9.5
			if pn.entity.IsSelf {
				fontSize = 12.5
				maxUnits = 12
			} else if pn.selected || pn.hovered {
				fontSize = 12
				maxUnits = 14
			}

			lbl := truncateVisualUnits(pn.entity.Name, maxUnits)
			tw := estimateLabelWidth(lbl, fontSize)
			sx := r.X + pn.lx
			gapY := float32(6)
			if pn.entity.IsSelf {
				gapY = 9
			}
			ly := r.Y + pn.ly + pn.radius + gapY

			box := labelBox{
				x1: sx - tw/2 - 9,
				y1: ly - 3,
				x2: sx + tw/2 + 9,
				y2: ly + fontSize + 8,
			}

			if !forceShow {
				collides := false
				for _, b := range placedBoxes {
					if !(box.x2 < b.x1 || box.x1 > b.x2 || box.y2 < b.y1 || box.y1 > b.y2) {
						collides = true
						break
					}
				}
				if collides {
					continue
				}
			}
			placedBoxes = append(placedBoxes, box)

			lblAlpha := float32(1.0)
			if !forceShow {
				lblAlpha = float32(math.Max(0.48, 0.44+float64(pn.depthNorm)*0.56))
			}

			// Crisp translucent paper halo pill so label reads effortlessly over strata & filaments
			painter.Fill(
				ui.Rect{X: sx - tw/2 - 4, Y: ly - 1.5, W: tw + 8, H: fontSize + 3.5},
				backdropBg.Alpha(lblAlpha*0.88),
				4,
			)

			var lblCol style.Color
			switch {
			case pn.selected:
				if pal.Dark {
					lblCol = style.Hex("#7DD3FC")
				} else {
					lblCol = style.Hex("#0369A1")
				}
			case pn.entity.IsSelf:
				if pal.Dark {
					lblCol = style.Hex("#FDE68A")
				} else {
					lblCol = style.Hex("#B45309")
				}
			default:
				if pal.Dark {
					lblCol = style.Hex("#E6F0FF").Alpha(lblAlpha)
				} else {
					lblCol = style.Hex("#1E2430").Alpha(lblAlpha)
				}
			}
			drawCanvasText(painter, sx-tw/2, ly, lbl, fontSize, lblCol)
		}

		// 7. Top-left minimal frosted Atlas HUD readout
		hudTitle := "全景识海 · 多域脉络"
		if !layout.panoramic {
			hudTitle = "单域识海 · 四层语义脉络"
			for _, rm := range snap.overview.Realms {
				if rm.ID == snap.activeRealmID && strings.TrimSpace(rm.Name) != "" {
					hudTitle = rm.Name + " · 识海脉络"
					break
				}
			}
		}
		hudSub := fmt.Sprintf("%d 节点 · %d 关联 · %d 层 · 拖拽旋转 · Shift+拖拽平移 · 滚轮缩放", len(projected), len(layout.relations), len(visibleLayers))
		if !p.constView3D {
			hudSub = fmt.Sprintf("%d 节点 · %d 关联 · 2D 平面星图 · 拖拽平移 · 滚轮缩放", len(projected), len(layout.relations))
		}
		hudTitleW := estimateLabelWidth(hudTitle, 12.5)
		hudSubW := estimateLabelWidth(hudSub, 10.5)
		hudW := float32(math.Min(float64(r.W)-28, math.Max(float64(hudTitleW), float64(hudSubW))+26))
		hudCard := ui.Rect{X: r.X + 14, Y: r.Y + 12, W: hudW, H: 46}
		hudBg := style.RGBA(255, 255, 255, 0.86)
		hudBorder := pal.Border.Alpha(0.75)
		if pal.Dark {
			hudBg = style.RGBA(20, 22, 28, 0.84)
		}
		painter.Fill(hudCard, hudBg, 10)
		painter.Border(hudCard, hudBorder, 1, 10)
		drawCanvasText(painter, hudCard.X+12, hudCard.Y+8, hudTitle, 12.5, pal.Ink)
		drawCanvasText(painter, hudCard.X+12, hudCard.Y+26, hudSub, 10.5, pal.Muted)
	})
}

func drawStratifiedLayerPlate(
	painter *ui.Painter,
	r ui.Rect,
	proj canvasProjection,
	layer stratumMeta,
	dark bool,
	highlighted bool,
) {
	const segs = 96
	var disc ui.Path
	for i := 0; i <= segs; i++ {
		ang := float64(i) / float64(segs) * math.Pi * 2
		px := math.Cos(ang) * layer.radiusX
		pz := math.Sin(ang) * layer.radiusZ
		lx, ly, _, _ := proj.project3D(px, layer.y, pz)
		sx, sy := r.X+lx, r.Y+ly
		if i == 0 {
			disc.MoveTo(sx, sy)
		} else {
			disc.LineTo(sx, sy)
		}
	}
	disc.Close()

	// 1. Translucent horizontal elliptical glass plate surface
	var fillAlpha, strokeAlpha, lineW float32
	if dark {
		if highlighted {
			fillAlpha, strokeAlpha, lineW = 0.10, 0.56, 1.45
		} else {
			fillAlpha, strokeAlpha, lineW = 0.048, 0.28, 0.95
		}
	} else {
		if highlighted {
			fillAlpha, strokeAlpha, lineW = 0.068, 0.48, 1.45
		} else {
			fillAlpha, strokeAlpha, lineW = 0.032, 0.24, 0.95
		}
	}
	painter.FillPath(&disc, layer.accent.Alpha(fillAlpha))
	painter.StrokePath(&disc, lineW, layer.accent.Alpha(strokeAlpha))

	// 2. Inner concentric architectural dashed guide ring (56% radius)
	guideCol := style.RGBA(100, 116, 139, 0.14)
	if dark {
		guideCol = style.RGBA(148, 163, 184, 0.15)
	}
	const ringSegs = 72
	for i := 0; i < ringSegs; i += 2 {
		a0 := float64(i) / float64(ringSegs) * math.Pi * 2
		a1 := float64(i+1) / float64(ringSegs) * math.Pi * 2
		x0, y0, _, _ := proj.project3D(math.Cos(a0)*layer.radiusX*0.56, layer.y, math.Sin(a0)*layer.radiusZ*0.56)
		x1, y1, _, _ := proj.project3D(math.Cos(a1)*layer.radiusX*0.56, layer.y, math.Sin(a1)*layer.radiusZ*0.56)
		painter.Line(r.X+x0, r.Y+y0, r.X+x1, r.Y+y1, 0.8, guideCol)
	}

	// 3. Subtle cardinal rim tick marks for crisp 3D orientation cue
	tickAlpha := float32(0.28)
	if dark {
		tickAlpha = 0.36
	}
	tickCol := layer.accent.Alpha(tickAlpha)
	for k := 0; k < 4; k++ {
		a := float64(k) * math.Pi / 2
		ix, iy, _, _ := proj.project3D(math.Cos(a)*layer.radiusX*0.94, layer.y, math.Sin(a)*layer.radiusZ*0.94)
		ox, oy, _, _ := proj.project3D(math.Cos(a)*layer.radiusX, layer.y, math.Sin(a)*layer.radiusZ)
		painter.Line(r.X+ix, r.Y+iy, r.X+ox, r.Y+oy, 0.95, tickCol)
	}

	// 4. Right-edge horizontal leader line + floating stratum label (always stays on right rim while orbiting)
	tRight := math.Atan2(-layer.radiusZ*proj.sinY, layer.radiusX*proj.cosY)
	rimLX, rimLY, _, _ := proj.project3D(math.Cos(tRight)*layer.radiusX, layer.y, math.Sin(tRight)*layer.radiusZ)
	rimX, rimY := r.X+rimLX, r.Y+rimLY

	labelText := fmt.Sprintf("%s (%d)", layer.label, layer.nodeCount)
	textW := estimateLabelWidth(labelText, 11)
	rightMargin := float32(14)
	desiredLeaderEnd := rimX + float32(math.Max(24, 42*proj.scale))
	maxTextEnd := r.X + r.W - rightMargin
	labelStartX := float32(math.Min(float64(desiredLeaderEnd+6), float64(maxTextEnd-textW)))
	leaderEndX := float32(math.Max(float64(rimX+4), float64(labelStartX-6)))

	// Rim anchor pip
	pipR := float32(2.4)
	if highlighted {
		pipR = 3.2
	}
	pipAlpha := float32(0.80)
	if dark {
		pipAlpha = 0.88
	}
	painter.Fill(ui.Rect{X: rimX - pipR, Y: rimY - pipR, W: pipR * 2, H: pipR * 2}, layer.accent.Alpha(pipAlpha), pipR)

	// Fine horizontal guide hairline
	if leaderEndX > rimX+4 {
		lineAlpha := float32(0.26)
		if highlighted {
			lineAlpha = 0.52
		} else if dark {
			lineAlpha = 0.30
		}
		painter.Line(rimX+4, rimY, leaderEndX, rimY, 0.9, layer.accent.Alpha(lineAlpha))
	}

	// Stratum label pill with clean paper backdrop
	pillBg := style.RGBA(255, 255, 255, 0.92)
	txtCol := style.RGBA(71, 85, 105, 0.90)
	if dark {
		pillBg = style.RGBA(15, 17, 21, 0.90)
		txtCol = style.RGBA(203, 213, 225, 0.84)
	}
	if highlighted {
		txtCol = layer.accent
	}
	painter.Fill(ui.Rect{X: labelStartX - 4, Y: rimY - 8.5, W: textW + 8, H: 17}, pillBg, 4)
	drawCanvasText(painter, labelStartX, rimY-6.5, labelText, 11, txtCol)
}

func drawPearlNode(painter *ui.Painter, r ui.Rect, pn projectedNode, dark, is3D, searchHit bool) {
	sx := r.X + pn.lx
	sy := r.Y + pn.ly
	core, _ := entityNodeColor(pn.entity, dark)

	baseAlpha := float32(0.54) + 0.46*pn.depthNorm
	if pn.dimmed {
		if dark {
			baseAlpha = 0.16
		} else {
			baseAlpha = 0.20
		}
	}
	if pn.selected || pn.hovered || pn.entity.IsSelf || searchHit {
		baseAlpha = 1.0
	}
	rad := pn.radius

	// 1. Soft contact shadow directly on the horizontal 3D glass stratum plate
	if is3D && !pn.dimmed {
		shCol := style.RGBA(15, 23, 42, 0.11*baseAlpha)
		if dark {
			shCol = style.RGBA(0, 0, 0, 0.42*baseAlpha)
		}
		painter.FillPath(ellipsePath(sx, sy+rad*0.72, rad*0.92, rad*0.36, 18), shCol)
	}

	rimStroke := style.Hex("#FFFFFF")
	if dark {
		rimStroke = style.Hex("#0F1115")
	}

	if pn.entity.IsSelf {
		// Concentric gold astronomical anchor for "我" (matching ConstellationCosmosCanvas.tsx)
		outerRingR := rad * 1.75
		midRingR := rad * 1.25
		coreR := rad * 0.78
		pipR := rad * 0.26

		ringCol1 := style.RGBA(184, 134, 11, 0.42*baseAlpha)
		ringCol2 := style.RGBA(184, 134, 11, 0.24*baseAlpha)
		pipCol := style.Hex("#FFFBEB")
		if dark {
			ringCol1 = style.RGBA(234, 179, 8, 0.45*baseAlpha)
			ringCol2 = style.RGBA(255, 255, 255, 0.24*baseAlpha)
			pipCol = style.Hex("#FEF9C3")
		}
		painter.Border(ui.Rect{X: sx - outerRingR, Y: sy - outerRingR, W: outerRingR * 2, H: outerRingR * 2}, ringCol1, 1.1, outerRingR)
		painter.Border(ui.Rect{X: sx - midRingR, Y: sy - midRingR, W: midRingR * 2, H: midRingR * 2}, ringCol2, 0.9, midRingR)
		bodyRect := ui.Rect{X: sx - coreR, Y: sy - coreR, W: coreR * 2, H: coreR * 2}
		painter.Fill(bodyRect, core.Alpha(baseAlpha), coreR)
		painter.Border(bodyRect, rimStroke.Alpha(baseAlpha), 1.6, coreR)
		painter.Fill(ui.Rect{X: sx - pipR, Y: sy - pipR, W: pipR * 2, H: pipR * 2}, pipCol.Alpha(baseAlpha), pipR)
	} else {
		emphasized := pn.selected || pn.hovered || searchHit
		// Translucent outer mineral halo for high-importance hubs
		if (pn.entity.Importance >= 4 || emphasized) && !pn.dimmed {
			haloR := rad * 1.38
			haloAlpha := float32(0.11)
			if dark {
				haloAlpha = 0.16
			}
			painter.Fill(
				ui.Rect{X: sx - haloR, Y: sy - haloR, W: haloR * 2, H: haloR * 2},
				core.Alpha(haloAlpha*baseAlpha),
				haloR,
			)
		}

		// Main translucent mineral pearl core + crisp white/obsidian rim
		bodyR := rad * 0.88
		fillCol := core.Alpha(0.92 * baseAlpha)
		if pn.selected {
			if dark {
				fillCol = style.Hex("#EAB308")
			} else {
				fillCol = style.Hex("#B8860B")
			}
		} else if emphasized {
			fillCol = core
		} else if pn.dimmed {
			fillCol = core.Alpha(0.35 * baseAlpha)
		}
		bodyRect := ui.Rect{X: sx - bodyR, Y: sy - bodyR, W: bodyR * 2, H: bodyR * 2}
		painter.Fill(bodyRect, fillCol, bodyR)
		painter.Border(bodyRect, rimStroke.Alpha(baseAlpha), 1.4, bodyR)

		// Subtle inner specular highlight pip for glass-pin feel
		if !pn.dimmed && rad >= 5.5 {
			specR := float32(math.Max(1.1, float64(rad)*0.20))
			specX := sx - rad*0.26
			specY := sy - rad*0.26
			painter.Fill(
				ui.Rect{X: specX - specR, Y: specY - specR, W: specR * 2, H: specR * 2},
				style.RGBA(255, 255, 255, 0.48*baseAlpha),
				specR,
			)
		}
	}

	// Precision concentric gold selection / hover / search focus ring
	if pn.selected || pn.hovered || searchHit {
		ringR := rad + 5.5
		ringCol := style.RGBA(0, 0, 0, 0.36)
		ringW := float32(1.0)
		if dark {
			ringCol = style.RGBA(255, 255, 255, 0.55)
		}
		if pn.selected || searchHit {
			ringCol = style.Hex("#B8860B")
			if dark {
				ringCol = style.Hex("#D4A843")
			}
			ringW = 1.5
		}
		painter.Border(ui.Rect{X: sx - ringR, Y: sy - ringR, W: ringR * 2, H: ringR * 2}, ringCol, ringW, ringR)
		if pn.selected {
			ring2R := rad + 11
			ring2Col := style.RGBA(184, 134, 11, 0.32)
			if dark {
				ring2Col = style.RGBA(212, 168, 67, 0.35)
			}
			painter.Border(ui.Rect{X: sx - ring2R, Y: sy - ring2R, W: ring2R * 2, H: ring2R * 2}, ring2Col, 0.9, ring2R)
		}
	}
}

func drawDashedLine(painter *ui.Painter, x0, y0, x1, y1, dashLen, gapLen, width float32, c style.Color) {
	dx, dy := x1-x0, y1-y0
	total := float32(math.Hypot(float64(dx), float64(dy)))
	if total <= 0.5 {
		return
	}
	ux, uy := dx/total, dy/total
	step := dashLen + gapLen
	for d := float32(0); d < total; d += step {
		end := d + dashLen
		if end > total {
			end = total
		}
		painter.Line(x0+ux*d, y0+uy*d, x0+ux*end, y0+uy*end, width, c)
	}
}

func drawDashedEllipse(painter *ui.Painter, cx, cy, rx, ry float32, segs int, width float32, c style.Color) {
	for i := 0; i < segs; i += 2 {
		a0 := float64(i) / float64(segs) * math.Pi * 2
		a1 := float64(i+1) / float64(segs) * math.Pi * 2
		x0 := cx + float32(math.Cos(a0))*rx
		y0 := cy + float32(math.Sin(a0))*ry
		x1 := cx + float32(math.Cos(a1))*rx
		y1 := cy + float32(math.Sin(a1))*ry
		painter.Line(x0, y0, x1, y1, width, c)
	}
}

func ellipsePath(cx, cy, rx, ry float32, segs int) *ui.Path {
	var path ui.Path
	for i := 0; i <= segs; i++ {
		a := float64(i) / float64(segs) * math.Pi * 2
		x := cx + float32(math.Cos(a))*rx
		y := cy + float32(math.Sin(a))*ry
		if i == 0 {
			path.MoveTo(x, y)
		} else {
			path.LineTo(x, y)
		}
	}
	path.Close()
	return &path
}

func (p *Page) hitTestNode(lx, ly float32) string {
	// Reverse order: frontmost node (highest z, drawn last) wins
	for i := len(p.constProjected) - 1; i >= 0; i-- {
		pn := p.constProjected[i]
		hitR := float32(math.Max(13, float64(pn.radius)+7))
		dx := lx - pn.lx
		dy := ly - pn.ly
		if dx*dx+dy*dy <= hitR*hitR {
			return pn.entity.ID
		}
	}
	return ""
}

func (p *Page) selectConstellationNode(id string, entities []api.NoosphereEntity) {
	p.constSelectedID = id
	for _, e := range entities {
		if e.ID == id {
			p.editEntID = e.ID
			p.editEntSummary = e.Summary
			p.setTextVal(sigEditEntSummary, e.Summary)
			p.newRelFromID = e.ID
			break
		}
	}
}

func entityMatchesSearch(ent api.NoosphereEntity, q string) bool {
	if q == "" {
		return true
	}
	hay := strings.ToLower(ent.Name + " " + ent.Kind + " " + ent.Summary + " " + strings.Join(ent.Tags, " "))
	return strings.Contains(hay, q)
}

func (p *Page) renderConstellationInspector(
	pal theme.Palette,
	snap pageSnapshot,
	layout stratifiedLayout,
) {
	var selected *api.NoosphereEntity
	entByID := make(map[string]api.NoosphereEntity, len(layout.entities))
	for i := range layout.entities {
		e := layout.entities[i]
		entByID[e.ID] = e
		if e.ID == p.constSelectedID {
			cp := e
			selected = &cp
		}
	}

	ui.Column().
		Key("constellation-inspector").
		Style(style.Width(316), style.Height(style.Fill), style.NoShrink(true), style.Background(pal.SidebarBg), style.BorderColor(pal.Border), style.BorderWidth(0, 0, 0, 1)).
		Children(func() {
			ui.ScrollView().Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.Padding(14, 14), style.Gap(12)).Children(func() {
					if selected == nil {
						braunSectionHeader(pal, "orbit", "脉络检视", fmt.Sprintf("%d 节点 · %d 连线 · %d 层", len(layout.entities), len(layout.relations), len(layout.layers)), func() {
							closeList := braunBtn(pal, "insp-list-close", "x", "", toneNeutral, 24).Label("收起节点列表")
							closeList.OnClick(func() {
								p.constInspectorOpen = false
								p.bump()
							})
						})

						if len(layout.entities) == 0 {
							braunEmpty(pal, "orbit", "暂无脉络节点", "点击上方「新建节点」添加人物、项目、系统或目标节点。")
							return
						}

						ui.Text("点击画布节点或从下方列表快速聚焦：").Style(style.FontSize(11.5), style.TextColor(pal.Muted))
						ui.Dynamic(func() {
							q := strings.ToLower(strings.TrimSpace(p.textSig(sigConstSearch).Get()))
							ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
								for _, e := range layout.entities {
									e := e
									if q != "" && !entityMatchesSearch(e, q) {
										continue
									}
									core, _ := entityNodeColor(e, pal.Dark)
									row := ui.Row().
										Key("inspector-pick-"+e.ID).
										Style(
											style.Width(style.Fill),
											style.Padding(7, 9),
											style.Gap(7),
											style.Radius(8),
											style.Background(pal.CardBg),
											style.BorderWidth(1),
											style.BorderColor(pal.Border),
											style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)),
											style.Align(style.Center),
											style.Cursor(style.CursorPointer),
										).
										Label("检视 · " + e.Name)
									row.Children(func() {
										theme.StatusDot(core, 7)
										ui.Text(e.Name).Style(style.FontSize(12.5), style.FontWeight(580), style.TextColor(pal.Ink), style.Grow(1), style.SingleLine(true), style.Ellipsis("…"))
										braunBadge(entityKindLabel(e.Kind), pal.Muted, pal.WellBg)
									})
									row.OnClick(func() {
										p.selectConstellationNode(e.ID, layout.entities)
										p.bump()
									})
								}
							})
						})
						return
					}

					// Selected entity detail view
					core, _ := entityNodeColor(*selected, pal.Dark)
					ui.Text("详细档案 · ENTITY PROFILE").Style(style.Font("monospace"), style.FontSize(9.5), style.FontWeight(700), style.TextColor(nooGold(pal)), style.SingleLine(true))
					ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
						theme.StatusDot(core, 10)
						ui.Text(selected.Name).Style(style.FontSize(15), style.FontWeight(700), style.TextColor(pal.Ink), style.Grow(1), style.SingleLine(true), style.Ellipsis("…"))
						closeBtn := braunBtn(pal, "insp-close", "x", "", toneNeutral, 24).Label("取消选中")
						closeBtn.OnClick(func() {
							p.constSelectedID = ""
							p.bump()
						})
					})

					ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Wrap(true)).Children(func() {
						braunBadge(entityKindLabel(selected.Kind), core, core.Alpha(0.14))
						if selected.RealmID != "" {
							braunMonoBadge(realmDisplayName(snap.overview.Realms, selected.RealmID), pal.Muted, pal.WellBg)
						}
						imp := selected.Importance
						if imp <= 0 {
							imp = 3
						}
						braunMonoBadge(fmt.Sprintf("重要度 %d/5", imp), pal.Amber, pal.AmberSoft)
						if selected.IsSelf {
							braunBadge("核心锚点", nooGold(pal), nooGoldSoft(pal))
						}
					})

					// Primary CTA matching OrreryConstellation.tsx: "围绕此节点推演"
					selCopy := *selected
					braunBtn(pal, "insp-mirror-entity", "compass", "围绕此节点推演", tonePrimary, 30).Style(style.Width(style.Fill)).OnClick(func() {
						prompt := fmt.Sprintf("围绕「%s」，结合我的识海原则和历史记忆，帮我梳理当前最关键的判断与下一步建议。", selCopy.Name)
						p.councilPromptBuf = prompt
						p.setTextVal(sigCouncilPrompt, prompt)
						p.councilSubMode = "council"
						p.bump()
						p.SetTab(state.NoosphereTabCouncil)
					})

					if p.editEntID != selected.ID {
						p.editEntID = selected.ID
						p.editEntSummary = selected.Summary
						p.setTextVal(sigEditEntSummary, selected.Summary)
					}

					// Editable summary
					braunSubCard(pal, "insp-summary-card", func() {
						ui.Text("概述").Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(pal.Muted))
						braunTextArea(pal, "insp-summary-in", p.textSig(sigEditEntSummary), "补充该节点的背景、定位与协作要点…", 64)
						ui.Row().Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(6)).Children(func() {
							saveBtn := braunBtn(pal, "insp-save-ent", "check", "保存节点", tonePrimary, 26)
							saveBtn.OnClick(func() {
								upd := selCopy
								upd.Summary = strings.TrimSpace(p.textVal(sigEditEntSummary))
								p.upsertEntity(upd)
							})
							if !selected.IsSelf {
								delBtn := braunBtn(pal, "insp-del-ent", "trash", "删除节点", toneDanger, 26)
								delBtn.OnClick(func() {
									p.deleteEntity(selCopy.ID, snap.activeRealmID)
								})
							}
						})
					})

					// Tags
					if len(selected.Tags) > 0 {
						ui.Row().Style(style.Width(style.Fill), style.Gap(5), style.Wrap(true)).Children(func() {
							for i, tag := range selected.Tags {
								ui.Box().Key(fmt.Sprintf("ent-tag-%d", i)).Children(func() {
									braunBadge("#"+tag, pal.Muted, pal.WellBg)
								})
							}
						})
					}

					// Connected Relations
					var rels []api.NoosphereRelation
					for _, rel := range layout.relations {
						if rel.FromID == selected.ID || rel.ToID == selected.ID {
							rels = append(rels, rel)
						}
					}

					braunSubCard(pal, "insp-relations-card", func() {
						ui.Row().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
							ui.Textf("关联主体 (%d)", len(rels)).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(pal.Ink), style.Grow(1))
							addRelBtn := braunBtn(pal, "insp-add-rel", "plus", "添加连线", toneAccentSoft, 24)
							addRelBtn.OnClick(func() {
								p.newRelFromID = selCopy.ID
								p.showAddRelation = true
								p.showAddEntity = false
								p.bump()
							})
						})

						if len(rels) == 0 {
							ui.Text("暂无连线关系").Style(style.FontSize(11.5), style.TextColor(pal.Subtle))
						} else {
							ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
								for _, rel := range rels {
									rel := rel
									otherID := rel.ToID
									dir := "→"
									if rel.ToID == selected.ID {
										otherID = rel.FromID
										dir = "←"
									}
									otherName := otherID
									if oe, ok := entByID[otherID]; ok {
										otherName = oe.Name
									}
									lbl := strings.TrimSpace(rel.Label)
									if lbl == "" {
										lbl = rel.Rel
									}

									ui.Row().
										Key("insp-rel-"+rel.ID).
										Style(style.Width(style.Fill), style.Padding(6, 8), style.Gap(6), style.Radius(7), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Align(style.Center)).
										Children(func() {
											jump := ui.ButtonBase().Key("insp-rel-jump-"+rel.ID).Style(style.Grow(1), style.Gap(5), style.Align(style.Center), style.Cursor(style.CursorPointer)).Children(func() {
												ui.Text(dir).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Orange))
												ui.Text(lbl).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(pal.Muted), style.SingleLine(true))
												ui.Text(otherName).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"))
											})
											jump.OnClick(func() {
												p.selectConstellationNode(otherID, snap.overview.Entities)
												p.bump()
											})
											delRel := braunBtn(pal, "del-rel-"+rel.ID, "trash", "", toneDanger, 22).Label("删除关系 " + lbl)
											delRel.OnClick(func() {
												p.deleteRelation(rel.ID, snap.activeRealmID)
											})
										})
								}
							})
						}
					})

					// Linked Memory Timeline (matching OrreryConstellation.tsx)
					var linkedMems []api.NoosphereMemory
					for _, mem := range snap.overview.Memories {
						matched := false
						for _, eid := range mem.EntityIDs {
							if eid == selected.ID {
								matched = true
								break
							}
						}
						if !matched && selected.Name != "" && (strings.Contains(mem.Title, selected.Name) || strings.Contains(mem.Content, selected.Name)) {
							matched = true
						}
						if matched {
							linkedMems = append(linkedMems, mem)
						}
					}
					braunSubCard(pal, "insp-memories-card", func() {
						ui.Textf("记忆时间轴 (%d)", len(linkedMems)).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(pal.Ink))
						if len(linkedMems) == 0 {
							ui.Text("暂无与该节点直接关联的记忆条目").Style(style.FontSize(11.5), style.TextColor(pal.Subtle))
						} else {
							ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
								for i, mem := range linkedMems {
									if i >= 5 {
										break
									}
									ui.Column().Key("insp-mem-"+mem.ID).
										Style(style.Width(style.Fill), style.Padding(7, 9), style.Radius(7), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Gap(3)).
										Children(func() {
											ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(5)).Children(func() {
												braunBadge(memoryKindLabel(mem.Kind), pal.Blue, pal.BlueSoft)
												ui.Text(mem.Title).Style(style.FontSize(12), style.FontWeight(620), style.TextColor(pal.Ink), style.Grow(1), style.SingleLine(true), style.Ellipsis("…"))
											})
											if mem.Content != "" {
												ui.Text(truncateRunes(mem.Content, 72)).Style(style.FontSize(11), style.TextColor(pal.Muted), style.LineHeight(1.4))
											}
										})
								}
							})
						}
					})
				})
			})
		})
}

// --- Async Constellation Actions ---

func (p *Page) upsertEntity(ent api.NoosphereEntity) {
	if !canFetchClient(p.client) {
		if ent.ID == "" {
			ent.ID = fmt.Sprintf("ent-local-%d", time.Now().UnixNano())
		}
		p.mu.Lock()
		updated := false
		for i := range p.overview.Entities {
			if p.overview.Entities[i].ID == ent.ID {
				p.overview.Entities[i] = ent
				updated = true
				break
			}
		}
		if !updated {
			p.overview.Entities = append(p.overview.Entities, ent)
		}
		p.clearEntityForm = true
		p.pendingSelectEntID = ent.ID
		p.mu.Unlock()
		p.notifyUI()
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		saved, err := p.client.UpsertNoosphereEntity(ctx, ent)
		if err != nil {
			if p.store != nil {
				p.store.PushToast("保存实体失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			p.notifyUI()
			return
		}
		p.mu.Lock()
		found := false
		for i := range p.overview.Entities {
			if p.overview.Entities[i].ID == saved.ID {
				p.overview.Entities[i] = saved
				found = true
				break
			}
		}
		if !found {
			p.overview.Entities = append(p.overview.Entities, saved)
		}
		p.clearEntityForm = true
		p.pendingSelectEntID = saved.ID
		p.mu.Unlock()
		if p.store != nil {
			p.store.PushToast("已保存实体: "+saved.Name, state.ToastSuccess, 2*time.Second)
		}
		p.notifyUI()
		p.loadOverview(p.currentActiveRealmID())
	}()
}

func (p *Page) deleteEntity(id, realmID string) {
	if !canFetchClient(p.client) {
		p.mu.Lock()
		next := p.overview.Entities[:0]
		for _, e := range p.overview.Entities {
			if e.ID != id {
				next = append(next, e)
			}
		}
		p.overview.Entities = next
		p.mu.Unlock()
		p.constSelectedID = ""
		p.notifyUI()
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		if err := p.client.DeleteNoosphereEntity(ctx, id); err != nil {
			if p.store != nil {
				p.store.PushToast("删除实体失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			p.notifyUI()
			return
		}
		p.mu.Lock()
		next := make([]api.NoosphereEntity, 0, len(p.overview.Entities))
		for _, e := range p.overview.Entities {
			if e.ID != id {
				next = append(next, e)
			}
		}
		p.overview.Entities = next
		p.pendingClearSelectEntID = id
		p.mu.Unlock()
		if p.store != nil {
			p.store.PushToast("已删除实体", state.ToastSuccess, 2*time.Second)
		}
		p.notifyUI()
		p.loadOverview(p.currentActiveRealmID())
	}()
}

func (p *Page) upsertRelation(rel api.NoosphereRelation) {
	if !canFetchClient(p.client) {
		if rel.ID == "" {
			rel.ID = fmt.Sprintf("rel-local-%d", time.Now().UnixNano())
		}
		p.mu.Lock()
		p.overview.Relations = append(p.overview.Relations, rel)
		p.clearRelationForm = true
		p.mu.Unlock()
		p.notifyUI()
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		saved, err := p.client.UpsertNoosphereRelation(ctx, rel)
		if err != nil {
			if p.store != nil {
				p.store.PushToast("保存关系失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			p.notifyUI()
			return
		}
		p.mu.Lock()
		p.overview.Relations = append(p.overview.Relations, saved)
		p.clearRelationForm = true
		p.mu.Unlock()
		if p.store != nil {
			p.store.PushToast("已建立节点关系", state.ToastSuccess, 2*time.Second)
		}
		p.notifyUI()
		p.loadOverview(p.currentActiveRealmID())
	}()
}

func (p *Page) deleteRelation(id, realmID string) {
	if !canFetchClient(p.client) {
		p.mu.Lock()
		next := make([]api.NoosphereRelation, 0, len(p.overview.Relations))
		for _, r := range p.overview.Relations {
			if r.ID != id {
				next = append(next, r)
			}
		}
		p.overview.Relations = next
		p.mu.Unlock()
		p.notifyUI()
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		if err := p.client.DeleteNoosphereRelation(ctx, id); err != nil {
			if p.store != nil {
				p.store.PushToast("删除关系失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			p.notifyUI()
			return
		}
		p.mu.Lock()
		next := make([]api.NoosphereRelation, 0, len(p.overview.Relations))
		for _, r := range p.overview.Relations {
			if r.ID != id {
				next = append(next, r)
			}
		}
		p.overview.Relations = next
		p.mu.Unlock()
		if p.store != nil {
			p.store.PushToast("已删除关系", state.ToastSuccess, 2*time.Second)
		}
		p.notifyUI()
		p.loadOverview(p.currentActiveRealmID())
	}()
}
