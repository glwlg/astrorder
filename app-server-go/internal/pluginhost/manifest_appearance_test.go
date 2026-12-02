package pluginhost

import "testing"

func TestManifestValidatesIconPacksAndSkins(t *testing.T) {
	m := &Manifest{
		SchemaVersion: 1,
		ID:            "studio-appearance-demo",
		Name:          "Studio Appearance Demo",
		Version:       "1.0.0",
		Category:      "appearance",
		Permissions:   []string{PermUISlots},
		Frontend: &FrontendSpec{
			Mode:  FrontendModeESM,
			Entry: "ui/entry.js",
		},
		Contributes: ContributesSpec{
			IconPacks: []IconPackContribution{
				{
					ID:           "demo-icons",
					Name:         "Demo Icons",
					Description:  "Custom icons pack",
					PreviewIcons: []string{"chat", "bot", "settings"},
				},
			},
			Skins: []SkinContribution{
				{
					ID:           "demo-skin",
					Name:         "Demo Skin",
					Description:  "Custom surface skin",
					ColorSchemes: []string{"light", "dark"},
					Preview:      map[string]string{"bg": "#f6f5f0", "accent": "#ea580c"},
				},
			},
		},
	}
	m.Normalize()
	if err := m.Validate(); err != nil {
		t.Fatalf("expected valid appearance manifest, got error: %v", err)
	}

	dupIcon := *m
	dupIcon.Contributes.IconPacks = append(append([]IconPackContribution(nil), m.Contributes.IconPacks...), IconPackContribution{
		ID:   "demo-icons",
		Name: "Duplicate Icons",
	})
	if err := dupIcon.Validate(); err == nil {
		t.Fatalf("expected duplicate icon_pack id validation failure")
	}

	badSkin := *m
	badSkin.Contributes.Skins = []SkinContribution{{ID: "Invalid Skin!", Name: "Bad"}}
	if err := badSkin.Validate(); err == nil {
		t.Fatalf("expected invalid skin id validation failure")
	}

	merged := mergeHybridContributes(ContributesSpec{}, m.Contributes)
	if len(merged.IconPacks) != 1 || merged.IconPacks[0].ID != "demo-icons" {
		t.Fatalf("expected merged icon packs to include demo-icons, got %+v", merged.IconPacks)
	}
	if len(merged.Skins) != 1 || merged.Skins[0].ID != "demo-skin" {
		t.Fatalf("expected merged skins to include demo-skin, got %+v", merged.Skins)
	}
}
