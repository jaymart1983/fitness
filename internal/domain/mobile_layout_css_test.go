package domain

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestMobileTopBarCSSCascadeGuard prevents regression of the CSS cascade bug where
// desktop .nav-links / .global-actions rules declared after @media (max-width: 768px)
// overrode display: none on mobile viewports.
func TestMobileTopBarCSSCascadeGuard(t *testing.T) {
	layoutPath := filepath.Join("..", "..", "web", "src", "routes", "+layout.svelte")
	raw, err := os.ReadFile(layoutPath)
	if err != nil {
		t.Fatalf("read %s: %v", layoutPath, err)
	}
	src := string(raw)
	styleIdx := strings.Index(src, "<style>")
	if styleIdx < 0 {
		t.Fatal("missing <style> block in +layout.svelte")
	}
	css := src[styleIdx:]

	mediaIdx := strings.LastIndex(css, "@media (max-width: 768px)")
	if mediaIdx < 0 {
		t.Fatal("missing @media (max-width: 768px) block in +layout.svelte")
	}

	beforeMedia := css[:mediaIdx]
	mediaBlock := css[mediaIdx:]

	// Desktop base declarations MUST precede @media (max-width: 768px).
	if !strings.Contains(beforeMedia, ".nav-links {") {
		t.Fatal("expected base .nav-links declaration before @media (max-width: 768px)")
	}
	if !strings.Contains(beforeMedia, ".global-actions {") {
		t.Fatal("expected base .global-actions declaration before @media (max-width: 768px)")
	}
	if !strings.Contains(beforeMedia, ".mobile-menu-btn {") {
		t.Fatal("expected base .mobile-menu-btn declaration before @media (max-width: 768px)")
	}
	if !strings.Contains(beforeMedia, ".mobile-scope-btn {") {
		t.Fatal("expected base .mobile-scope-btn declaration before @media (max-width: 768px)")
	}
	if !strings.Contains(beforeMedia, ".profile-col {") {
		t.Fatal("expected base .profile-col declaration before @media (max-width: 768px)")
	}

	// Mobile media query MUST hide desktop nav/actions and inline profile column, and show hamburger + scope dropdown cleanly.
	for _, want := range []string{
		".mobile-menu-btn",
		".mobile-scope-btn",
		".mobile-scope-drawer",
		".profile-col",
		"display: inline-flex;",
		".nav-links,",
		".global-actions",
		"display: none;",
		"justify-content: space-between;",
		"box-sizing: border-box;",
	} {
		if !strings.Contains(mediaBlock, want) {
			t.Fatalf("expected @media (max-width: 768px) block to contain %q", want)
		}
	}

	// No base .nav-links {, .global-actions {, or .mobile-scope-btn { rules may appear AFTER the mobile media query.
	if strings.Contains(mediaBlock, "\n  .nav-links {") || strings.Contains(mediaBlock, "\n  .global-actions {") {
		t.Fatal("desktop .nav-links or .global-actions declaration appears after @media (max-width: 768px), overriding mobile display: none")
	}
}
