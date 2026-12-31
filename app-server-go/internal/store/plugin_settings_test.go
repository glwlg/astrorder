package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestMigrateCuratedPluginDefaultsFreshInstall(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "fresh.db"))
	if err != nil {
		t.Fatalf("open fresh store: %v", err)
	}
	defer st.Close()

	migrated, err := st.MigrateCuratedPluginDefaults(ctx)
	if err != nil {
		t.Fatalf("MigrateCuratedPluginDefaults failed: %v", err)
	}
	if migrated {
		t.Fatalf("fresh install must not backfill legacy plugin defaults")
	}

	ver, err := st.GetPreference(ctx, PrefPluginsDefaultsVersion)
	if err != nil || !ver.Exists || ver.Value != PluginsDefaultsVersionV2 {
		t.Fatalf("expected defaults version %q, got exists=%v val=%v err=%v", PluginsDefaultsVersionV2, ver.Exists, ver.Value, err)
	}
	enabledPref, err := st.GetPreference(ctx, PrefPluginsEnabled)
	if err != nil {
		t.Fatalf("read plugins:enabled: %v", err)
	}
	if enabledPref.Exists {
		t.Fatalf("fresh install must leave plugins:enabled unset, got %#v", enabledPref.Value)
	}
}

func TestMigrateCuratedPluginDefaultsLegacyUpgradePreservesToggles(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "legacy.db"))
	if err != nil {
		t.Fatalf("open legacy store: %v", err)
	}
	defer st.Close()

	// Simulate an existing pre-curated installation with prior saved preferences:
	// user explicitly turned off colab-compute, im-bridge, and mermaid-viewer.
	if err := st.SetPreference(ctx, PrefPluginsEnabled, map[string]any{
		"colab-compute":  false,
		"im-bridge":      false,
		"mermaid-viewer": false,
	}, true); err != nil {
		t.Fatalf("seed legacy plugins:enabled: %v", err)
	}

	migrated, err := st.MigrateCuratedPluginDefaults(ctx)
	if err != nil {
		t.Fatalf("MigrateCuratedPluginDefaults failed: %v", err)
	}
	if !migrated {
		t.Fatalf("expected legacy install migration to backfill unset legacy defaults")
	}

	pref, err := st.GetPreference(ctx, PrefPluginsEnabled)
	if err != nil || !pref.Exists {
		t.Fatalf("expected plugins:enabled after migration, err=%v", err)
	}
	saved, ok := pref.Value.(map[string]any)
	if !ok {
		t.Fatalf("expected map value, got %T", pref.Value)
	}

	// Explicit user opt-outs MUST be preserved.
	for _, explicitOff := range []string{"colab-compute", "im-bridge", "mermaid-viewer"} {
		if saved[explicitOff] != false {
			t.Fatalf("explicit %s=false must be preserved, got %#v", explicitOff, saved[explicitOff])
		}
	}

	// Every other V1 & V2 legacy default-ON plugin MUST be backfilled to true.
	for _, id := range LegacyDefaultEnabledPluginIDs {
		if id == "colab-compute" {
			continue
		}
		if saved[id] != true {
			t.Fatalf("expected V1 legacy default-ON plugin %q to be backfilled true, got %#v", id, saved[id])
		}
	}
	for _, id := range LegacyDefaultEnabledPluginIDsV2 {
		if id == "mermaid-viewer" {
			continue
		}
		if saved[id] != true {
			t.Fatalf("expected V2 legacy default-ON plugin %q to be backfilled true, got %#v", id, saved[id])
		}
	}

	// Plugins that were ALREADY default-OFF before curated-v1 must NOT be turned on.
	for _, alreadyOff := range []string{
		"workspace-noosphere-avatar",
		"wechat-mp-secret",
		"three-viewer",
		"desktop-control",
		"workflow-git-worktree",
	} {
		if _, exists := saved[alreadyOff]; exists {
			t.Fatalf("previously default-OFF plugin %q must not be backfilled, got %#v", alreadyOff, saved[alreadyOff])
		}
	}

	// Verify idempotency: if user later turns workspace-noosphere OFF, restarting never flips it back.
	saved["workspace-noosphere"] = false
	if err := st.SetPreference(ctx, PrefPluginsEnabled, saved, true); err != nil {
		t.Fatalf("disable workspace-noosphere: %v", err)
	}
	migratedAgain, err := st.MigrateCuratedPluginDefaults(ctx)
	if err != nil {
		t.Fatalf("second MigrateCuratedPluginDefaults failed: %v", err)
	}
	if migratedAgain {
		t.Fatalf("expected second migration call to be a no-op")
	}
	pref2, err := st.GetPreference(ctx, PrefPluginsEnabled)
	if err != nil {
		t.Fatalf("re-read plugins:enabled: %v", err)
	}
	if pref2.Value.(map[string]any)["workspace-noosphere"] != false {
		t.Fatalf("user opt-out after migration must never be overwritten")
	}
}

func TestMigrateCuratedPluginDefaultsV1ToV2OnlyBackfillsV2(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "v1.db"))
	if err != nil {
		t.Fatalf("open v1 store: %v", err)
	}
	defer st.Close()

	// Simulate an installation already on curated-v1 where V1 plugins stay unset (OFF).
	if err := st.SetPreference(ctx, PrefPluginsDefaultsVersion, PluginsDefaultsVersionV1, true); err != nil {
		t.Fatalf("seed v1 version: %v", err)
	}

	migrated, err := st.MigrateCuratedPluginDefaults(ctx)
	if err != nil {
		t.Fatalf("MigrateCuratedPluginDefaults v1->v2 failed: %v", err)
	}
	if !migrated {
		t.Fatalf("expected v1->v2 upgrade to backfill V2 voice/dev defaults")
	}

	pref, err := st.GetPreference(ctx, PrefPluginsEnabled)
	if err != nil || !pref.Exists {
		t.Fatalf("expected plugins:enabled after v1->v2 migration")
	}
	saved := pref.Value.(map[string]any)
	// V1 plugins must remain untouched (not re-enabled!).
	if _, exists := saved["workspace-noosphere"]; exists {
		t.Fatalf("v1->v2 migration must not enable V1 plugin workspace-noosphere")
	}
	// V2 plugins must be backfilled true.
	for _, id := range LegacyDefaultEnabledPluginIDsV2 {
		if saved[id] != true {
			t.Fatalf("expected V2 plugin %q backfilled true, got %#v", id, saved[id])
		}
	}
}
