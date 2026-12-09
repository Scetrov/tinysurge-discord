package opengraph

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestParseColorFormats(t *testing.T) {
	t.Parallel()

	cases := []struct {
		raw    string
		want   int
		wantOK bool
	}{
		{"#ff6600", 0xFF6600, true},
		{"#F60", 0xFF6600, true},
		{"#112233ff", 0x112233, true},
		{"#11223300", 0, false}, // fully transparent rejected
		{"ff6600", 0xFF6600, true},
		{"rgb(30, 144, 255)", 0x1E90FF, true},
		{"rgb(100% 50% 0% / 80%)", 0xFF8000, true},
		{"rgba(255, 0, 0, 0)", 0, false},
		{"hsl(120, 100%, 50%)", 0x00FF00, true},
		{"hsl(240deg 100% 50% / 1)", 0x0000FF, true},
		{"rebeccapurple", 0x663399, true},
		{"Coral", 0xFF7F50, true},
		{"transparent", 0, false},
		{"currentColor", 0, false},
		{"not-a-color", 0, false},
		{"", 0, false},
	}

	for _, tc := range cases {
		got, ok := ParseColor(tc.raw)
		if ok != tc.wantOK || (ok && got != tc.want) {
			t.Errorf("ParseColor(%q) = (%#06x, %v), want (%#06x, %v)", tc.raw, got, ok, tc.want, tc.wantOK)
		}
	}
}

func TestDeterministicColorStability(t *testing.T) {
	t.Parallel()

	c1 := DeterministicColor("arstechnica.com")
	c2 := DeterministicColor("ARSTECHNICA.COM")
	c3 := DeterministicColor("lwn.net")

	if c1 != c2 {
		t.Errorf("DeterministicColor not case-insensitive: %#06x vs %#06x", c1, c2)
	}
	if c1 == c3 {
		t.Errorf("expected distinct deterministic colours for different domains")
	}
	if c1 <= 0 || c1 > 0xFFFFFF {
		t.Errorf("colour out of 24-bit bounds: %#x", c1)
	}
}

func TestParseHTMLOpenGraphAndColorPriority(t *testing.T) {
	t.Parallel()

	pageURL, _ := url.Parse("https://news.example.com/2026/12/deep-dive")
	doc := `<!doctype html>
<html>
<head>
  <title>Fallback HTML Title</title>
  <meta property="og:title" content="  Open Graph   Headline  ">
  <meta property="og:description" content="Concise OG summary of the article.">
  <meta property="og:image" content="/assets/hero.webp">
  <meta property="og:site_name" content="Example News">
  <meta name="author" content="Dr. Ada Lovelace">
  <meta name="theme-color" content="#ffffff" media="(prefers-color-scheme: light)">
  <meta name="theme-color" content="#1e293b" media="(prefers-color-scheme: dark)">
  <link rel="apple-touch-icon" href="/icons/touch.png">
  <link rel="canonical" href="/2026/12/deep-dive">
</head>
<body><p>Hello</p></body>
</html>`

	meta, err := ParseHTML(strings.NewReader(doc), pageURL)
	if err != nil {
		t.Fatalf("ParseHTML error: %v", err)
	}

	if meta.Title != "Open Graph Headline" {
		t.Errorf("Title = %q, want %q", meta.Title, "Open Graph Headline")
	}
	if meta.Description != "Concise OG summary of the article." {
		t.Errorf("Description = %q", meta.Description)
	}
	if meta.ImageURL != "https://news.example.com/assets/hero.webp" {
		t.Errorf("ImageURL = %q", meta.ImageURL)
	}
	if meta.IconURL != "https://news.example.com/icons/touch.png" {
		t.Errorf("IconURL = %q", meta.IconURL)
	}
	if meta.CanonicalURL != "https://news.example.com/2026/12/deep-dive" {
		t.Errorf("CanonicalURL = %q", meta.CanonicalURL)
	}
	if meta.SiteName != "Example News" {
		t.Errorf("SiteName = %q", meta.SiteName)
	}
	if meta.Author != "Dr. Ada Lovelace" {
		t.Errorf("Author = %q", meta.Author)
	}
	if meta.Color == nil || *meta.Color != 0x1E293B {
		t.Fatalf("Color = %v, want 0x1E293B (dark theme-color preferred over white)", meta.Color)
	}
}

func TestParseHTMLPrefersBrandMaskColorOverBoilerplateWhite(t *testing.T) {
	t.Parallel()

	pageURL, _ := url.Parse("https://blog.example.org/post")
	doc := `<html><head>
		<meta name="theme-color" content="#ffffff">
		<link rel="mask-icon" href="/safari-pinned-tab.svg" color="#da532c">
	</head></html>`

	meta, err := ParseHTML(strings.NewReader(doc), pageURL)
	if err != nil {
		t.Fatal(err)
	}
	if meta.Color == nil || *meta.Color != 0xDA532C {
		t.Fatalf("expected mask-icon brand colour 0xDA532C over neutral #ffffff, got %v", meta.Color)
	}
}

func TestScraperBlocksLoopbackByDefaultAndAllowsOptIn(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><head>
			<meta property="og:title" content="Local Fixture Title">
			<meta name="theme-color" content="#38bdf8">
		</head></html>`))
	}))
	defer srv.Close()

	// Default SSRF protection blocks loopback connections.
	strictScraper := NewScraper(ScraperConfig{
		AllowPrivateNetworks: false,
	})
	if _, err := strictScraper.Fetch(context.Background(), srv.URL); err == nil {
		t.Fatal("expected SSRF block against loopback server when AllowPrivateNetworks=false")
	}

	// Opt-in allows loopback test fixtures.
	testScraper := NewScraper(ScraperConfig{
		AllowPrivateNetworks: true,
	})
	meta, err := testScraper.Fetch(context.Background(), srv.URL)
	if err != nil {
		t.Fatalf("Fetch failed with AllowPrivateNetworks=true: %v", err)
	}
	if meta.Title != "Local Fixture Title" || meta.Color == nil || *meta.Color != 0x38BDF8 {
		t.Fatalf("unexpected scraped metadata: %+v", meta)
	}
}

func TestScraperRejectsNonHTMLContentType(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		_, _ = w.Write([]byte("%PDF-1.7"))
	}))
	defer srv.Close()

	s := NewScraper(ScraperConfig{AllowPrivateNetworks: true})
	_, err := s.Fetch(context.Background(), srv.URL)
	if err == nil || !strings.Contains(err.Error(), "unsupported content-type") {
		t.Fatalf("expected unsupported content-type error, got %v", err)
	}
}
