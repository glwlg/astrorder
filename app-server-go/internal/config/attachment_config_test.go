package config

import (
	"slices"
	"testing"
)

func TestLoadAttachmentPolicy(t *testing.T) {
	cfgDefault, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfgDefault.MaxAttachmentSize != 200*1024*1024 {
		t.Fatalf("expected 200 MiB default max attachment size, got %d", cfgDefault.MaxAttachmentSize)
	}
	if !slices.Contains(cfgDefault.AllowedAttachmentTypes, "image/heic") || !slices.Contains(cfgDefault.AllowedAttachmentTypes, "image/avif") {
		t.Fatalf("expected HEIC/AVIF in default attachment types")
	}
	for _, want := range []string{"video/mp4", "video/webm", "video/quicktime", "video/x-matroska"} {
		if !slices.Contains(cfgDefault.AllowedAttachmentTypes, want) {
			t.Fatalf("expected %s in default attachment types", want)
		}
	}

	t.Setenv("ASTRORDER_MAX_ATTACHMENT_SIZE", "1234")
	t.Setenv("ASTRORDER_ALLOWED_ATTACHMENT_TYPES", "text/plain,image/png")
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaxAttachmentSize != 1234 || len(cfg.AllowedAttachmentTypes) != 2 || cfg.AllowedAttachmentTypes[0] != "text/plain" {
		t.Fatal("attachment policy not preserved")
	}
	t.Setenv("ASTRORDER_MAX_ATTACHMENT_SIZE", "0")
	if _, err := Load(""); err == nil {
		t.Fatal("zero size accepted")
	}
}
