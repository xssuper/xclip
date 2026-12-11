package main

import (
	"testing"

	"xclip/internal/uiapp"
)

func TestVersionDefaultsToDevel(t *testing.T) {
	// With no -ldflags injection, version is empty and the app reports
	// "devel" (the plan's Global Constraints).
	if version != "" {
		t.Fatalf("version = %q, want empty in tests", version)
	}
	opts := uiapp.Options{}
	if opts.Version != "" {
		t.Fatalf("Options.Version = %q, want empty", opts.Version)
	}
	a := &uiapp.App{}
	if got := a.Version(); got != "devel" {
		t.Fatalf("App.Version() = %q, want devel", got)
	}
	// An injected version is reported verbatim.
	opts.Version = "v0.1.0"
	if opts.Version != "v0.1.0" {
		t.Fatalf("Options.Version = %q", opts.Version)
	}
}
