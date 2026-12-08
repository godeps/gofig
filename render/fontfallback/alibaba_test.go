package fontfallback

import (
	"image"
	"image/color"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/math/fixed"
)

func TestAlibabaRegistryAndAliasFamilies(t *testing.T) {
	presets := AlibabaFontPresets()
	if len(presets) != 8 {
		t.Fatalf("expected 8 Alibaba ecosystem families, got %d", len(presets))
	}
	for _, p := range presets {
		if p.ID == "" || p.Name == "" || p.Bundled || p.Licensing != "vendor-free-commercial" || !strings.HasPrefix(p.OfficialURL, "https://") {
			t.Fatalf("invalid licensing metadata: %+v", p)
		}
	}
	// Callers must not mutate the global registry.
	presets[0].Aliases[0] = "destroyed"
	if AlibabaFontPresets()[0].Aliases[0] == "destroyed" {
		t.Fatal("registry returned mutable alias slice")
	}
	for _, tc := range []struct {
		actual, request string
		match           bool
	}{
		{"Alibaba PuHuiTi 3.0 55 Regular", "阿里巴巴普惠体", true},
		{"Alibaba PuHuiTi 3.0", "Alibaba PuHuiTi", true},
		{"Alibaba Sans Regular", "阿里巴巴普惠体西文", true},
		{"Alimama FangYuanTi Variable", "阿里妈妈方圆体", true},
		{"Alimama ShuHeiTi Bold", "阿里妈妈数黑体", true},
		{"DingTalk Sans Regular", "钉钉进步体", true},
		{"Alibaba Sans Serif", "Alibaba Sans", false},
		{"Alimama FangYuanTi", "Alimama ShuHeiTi", false},
		{"Alibaba Sans", "阿里巴巴普惠体", false},
	} {
		if got := familyMatches(tc.actual, tc.request); got != tc.match {
			t.Errorf("familyMatches(%q,%q)=%v, want %v", tc.actual, tc.request, got, tc.match)
		}
	}
	if !isDisplayOnlyAlibaba("阿里妈妈数黑体") || isDisplayOnlyAlibaba("阿里巴巴普惠体") {
		t.Fatal("font category regression")
	}
}

func TestAlibabaDefaultDiscoveryWithLocalProvisioning(t *testing.T) {
	root := t.TempDir()
	files := []string{
		"AlibabaPuHuiTi-3-55-Regular.ttf",
		"AlibabaSans-Regular.otf",
		"AlimamaShuHeiTi-Bold.ttf",
		"阿里妈妈方圆体.ttf",
		"AlimamaDongFangDaKai.ttf",
		"DingTalkJinBuTi.ttf",
		"AlibabaSans-Regular.woff2",
	}
	for _, name := range files {
		if err := os.WriteFile(filepath.Join(root, name), goregular.TTF, 0600); err != nil {
			t.Fatal(err)
		}
	}
	paths := Discover(root)
	if len(paths) != 6 {
		t.Fatalf("expected 6 installed fonts, got %d: %v", len(paths), paths)
	}
	for _, want := range files[:6] {
		if !slices.ContainsFunc(paths, func(s string) bool { return filepath.Base(s) == want }) {
			t.Errorf("missing installed font %q", want)
		}
	}
	// This is an on-host opt-in directory and not a remote download.
	t.Setenv("GOFIG_FONT_DIR", root)
	auto := Discover()
	for _, want := range files[:6] {
		if !slices.ContainsFunc(auto, func(s string) bool { return filepath.Base(s) == want }) {
			t.Errorf("default scan omitted %q", want)
		}
	}
	// Default scanning must never treat installed WOFF2 as native OpenType.
	if slices.ContainsFunc(auto, func(s string) bool { return strings.HasSuffix(s, ".woff2") }) {
		t.Fatal("WOFF2 scanned as installed OpenType")
	}
}

func TestAlibabaPromotionalFamilyNotUsedForBodyUnlessExplicit(t *testing.T) {
	// Synthetic font files intentionally retain Go Regular metadata. In production
	// an installed font exposes its own family name; test the explicit resolver
	// classification using that returned name.
	if !isDisplayOnlyAlibaba("Alimama ShuHeiTi") || isDisplayOnlyAlibaba("Alibaba Sans") {
		t.Fatal("promotional face policy")
	}
	c, err := NewDefault()
	if err != nil {
		t.Fatal(err)
	}
	target := image.NewRGBA(image.Rect(0, 0, 240, 60))
	if err := c.DrawLine(target, "abc 123", fixed.P(1, 42), 24, color.Black, "Alibaba Sans"); err != nil {
		t.Fatal(err)
	}
}
