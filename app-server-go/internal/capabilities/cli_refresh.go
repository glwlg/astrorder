package capabilities

import (
	"context"
	"encoding/json"
	"errors"
	"path"

	"astrorder.dev/app-server/internal/capabilities/officialskills"
	"astrorder.dev/app-server/internal/envtarget"
)

type officialCLIRefresh struct {
	folder string
	name   string
	files  map[string][]byte
}

// planOfficialCLIRefresh cleans up obsolete per-skill CLI binaries from
// legacy Astrorder-managed loose official modules and ensures their SKILL.md
// points to the single shared <home>/bin/aoa(.exe).
func planOfficialCLIRefresh(ctx context.Context, dest envtarget.Env, home, agent, bin string, _ []byte, caller []byte) ([]officialCLIRefresh, error) {
	var plans []officialCLIRefresh
	for _, skill := range officialskills.ListOfficialSkills() {
		if !skill.RequiresCLI || skill.Name == "astrorder-sessions" {
			continue
		}
		folder := path.Join(home, "skills", skill.Name)
		manifestPath := path.Join(folder, officialManifestFile)
		if err := checkOfficialTarget(ctx, dest, home, manifestPath); err != nil {
			continue
		}
		raw, err := dest.Read(ctx, manifestPath)
		if errors.Is(err, envtarget.ErrNotExist) || err != nil {
			continue
		}
		var manifest officialManifest
		if json.Unmarshal(raw, &manifest) != nil || manifest.Owner != officialManifestOwner ||
			manifest.Version != officialManifestVersion || manifest.Skill != skill.Name ||
			manifest.Agent != agent || manifest.CallerHash != payloadHash(caller) {
			continue
		}
		docBytes := renderLooseSkillMD(skill.Content, home, bin)
		hasLegacyBin := false
		for _, name := range supportedCLIBinaryNames {
			if manifest.Files["scripts/"+name] != "" {
				hasLegacyBin = true
				break
			}
		}
		if !hasLegacyBin && manifest.Files["SKILL.md"] == payloadHash(docBytes) {
			continue
		}
		plans = append(plans, officialCLIRefresh{
			folder: folder,
			name:   skill.Name,
			files:  map[string][]byte{"SKILL.md": docBytes},
		})
	}
	return plans, nil
}

func applyOfficialCLIRefresh(ctx context.Context, dest envtarget.Env, _, agent, _ string, _ []byte, plans []officialCLIRefresh) error {
	for _, plan := range plans {
		if err := writeOfficialFiles(ctx, dest, plan.folder, agent, plan.name, plan.files); err != nil {
			return err
		}
	}
	return nil
}
