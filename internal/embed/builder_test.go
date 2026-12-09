package embed

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Scetrov/tinysurge-discord/internal/miniflux"
	"github.com/Scetrov/tinysurge-discord/internal/opengraph"
)

func TestBuildCombinesOpenGraphAndRSSData(t *testing.T) {
	t.Parallel()

	color := 0x0EA5E9
	pubTime := time.Date(2026, 12, 9, 18, 30, 0, 0, time.UTC)

	entry := miniflux.Entry{
		ID:          77,
		Title:       "RSS Title",
		URL:         "https://www.securityweek.com/2026/quantum-safe-(kex)/",
		Author:      "newsroom@securityweek.com (Eduard Kovacs)",
		PublishedAt: pubTime,
		ReadingTime: 5,
		Content:     "<p>RSS body content</p>",
		Feed: miniflux.Feed{
			Title:   "SecurityWeek",
			SiteURL: "https://www.securityweek.com",
			Category: &miniflux.Category{
				ID:    2,
				Title: "Cybersecurity",
			},
		},
	}

	og := opengraph.Metadata{
		Title:       "OG Headline: Quantum-Safe KEX Rollout &amp; Benchmarks",
		Description: "Detailed measurements across modern Linux kernels.",
		ImageURL:    "https://www.securityweek.com/images/kex-banner.png",
		SiteName:    "SecurityWeek Online",
		IconURL:     "https://www.securityweek.com/favicon.png",
		Color:       &color,
	}

	got := Build(entry, og)

	if got.Title != "OG Headline: Quantum-Safe KEX Rollout & Benchmarks" {
		t.Errorf("Title = %q", got.Title)
	}
	if got.URL != entry.URL {
		t.Errorf("URL = %q, want %q", got.URL, entry.URL)
	}
	if got.Description != "Detailed measurements across modern Linux kernels." {
		t.Errorf("Description = %q", got.Description)
	}
	if got.Color != 0x0EA5E9 {
		t.Errorf("Color = %#06x, want 0x0EA5E9", got.Color)
	}
	if got.Image == nil || got.Image.URL != og.ImageURL {
		t.Fatalf("Image = %+v, want %q", got.Image, og.ImageURL)
	}
	if got.Author != nil {
		t.Errorf("expected no header author block, got %+v", got.Author)
	}
	if got.Footer == nil || got.Footer.IconURL != og.IconURL {
		t.Errorf("expected site icon in footer, got %+v", got.Footer)
	}
	if got.Timestamp != "2026-12-09T18:30:00Z" {
		t.Errorf("Timestamp = %q", got.Timestamp)
	}
	if got.Footer == nil || got.Footer.Text != "Cybersecurity • 5 min read" {
		t.Errorf("Footer = %+v", got.Footer)
	}

	fieldMap := make(map[string]string)
	for _, f := range got.Fields {
		fieldMap[f.Name] = f.Value
	}
	if fieldMap["Source"] != "SecurityWeek" {
		t.Errorf("Source field = %q", fieldMap["Source"])
	}
	if fieldMap["Author"] != "Eduard Kovacs" {
		t.Errorf("Author field = %q, want Eduard Kovacs", fieldMap["Author"])
	}
	// Parentheses in URL must be percent-escaped so Discord markdown links stay intact.
	if !strings.Contains(fieldMap["Link"], "%28kex%29") || !strings.Contains(fieldMap["Link"], "securityweek.com ↗") {
		t.Errorf("Link field = %q", fieldMap["Link"])
	}
}

func TestBuildFallbacksWhenOpenGraphUnavailable(t *testing.T) {
	t.Parallel()

	entry := miniflux.Entry{
		ID:      88,
		Title:   "Fallback RSS Article",
		URL:     "https://blog.example.dev/posts/88",
		Author:  "Grace Hopper <grace@example.dev>",
		Content: `<style>body{color:red}</style><p>First paragraph of the post.</p><img src="/media/diagram.png">`,
	}

	got := Build(entry, opengraph.Metadata{})

	if got.Title != "Fallback RSS Article" {
		t.Errorf("Title = %q", got.Title)
	}
	if got.Description != "First paragraph of the post." {
		t.Errorf("Description = %q", got.Description)
	}
	if got.Image == nil || got.Image.URL != "https://blog.example.dev/media/diagram.png" {
		t.Fatalf("expected fallback content <img> resolved to absolute URL, got %+v", got.Image)
	}
	if got.Color <= 0 || got.Color > 0xFFFFFF {
		t.Errorf("expected deterministic fallback colour, got %#x", got.Color)
	}

	fieldMap := make(map[string]string)
	for _, f := range got.Fields {
		fieldMap[f.Name] = f.Value
	}
	if fieldMap["Source"] != "blog.example.dev" {
		t.Errorf("Source fallback = %q, want blog.example.dev", fieldMap["Source"])
	}
	if fieldMap["Author"] != "Grace Hopper" {
		t.Errorf("Author = %q, want Grace Hopper", fieldMap["Author"])
	}
}

func TestBuildEnforcesDiscordLengthLimitsAndStripsUnsafeSchemes(t *testing.T) {
	t.Parallel()

	longTitle := strings.Repeat("A", 400)
	longDesc := strings.Repeat("word ", 200)

	entry := miniflux.Entry{
		Title: longTitle,
		URL:   "javascript:alert(1)",
		Enclosures: []miniflux.Enclosure{
			{URL: "data:image/png;base64,AAAA", MimeType: "image/png"},
			{URL: "https://cdn.example.com/photo.jpg", MimeType: "image/jpeg"},
		},
	}
	og := opengraph.Metadata{
		Description: longDesc,
		ImageURL:    "javascript:evil()",
	}

	got := Build(entry, og)

	if utf8.RuneCountInString(got.Title) > maxTitleRunes {
		t.Errorf("Title rune length %d exceeds %d", utf8.RuneCountInString(got.Title), maxTitleRunes)
	}
	if utf8.RuneCountInString(got.Description) > maxDescriptionRunes {
		t.Errorf("Description rune length %d exceeds %d", utf8.RuneCountInString(got.Description), maxDescriptionRunes)
	}
	if got.URL != "" {
		t.Errorf("expected javascript: URL to be stripped, got %q", got.URL)
	}
	if got.Image == nil || got.Image.URL != "https://cdn.example.com/photo.jpg" {
		t.Fatalf("expected safe HTTPS enclosure image after rejecting unsafe schemes, got %+v", got.Image)
	}
}

func TestBuildStripsSiteSuffixAndHidesDefaultCategory(t *testing.T) {
	t.Parallel()

	entry := miniflux.Entry{
		Title:       "Goroutine Leak Profiles",
		URL:         "https://go.dev/blog/x",
		ReadingTime: 20,
		Feed: miniflux.Feed{
			Title:    "The Go Blog",
			Category: &miniflux.Category{Title: "All"},
		},
	}
	got := Build(entry, opengraph.Metadata{Title: "Goroutine Leak Profiles - The Go Programming Language"})
	if got.Title != "Goroutine Leak Profiles" {
		t.Errorf("Title = %q", got.Title)
	}
	if got.Footer == nil || got.Footer.Text != "20 min read" {
		t.Errorf("Footer = %+v", got.Footer)
	}

	// Suffix matching a known site name is stripped even when RSS title differs.
	got = Build(miniflux.Entry{Title: "Other", URL: "https://news.example.com/a", Feed: miniflux.Feed{Title: "Example News"}},
		opengraph.Metadata{Title: "Real Headline | Example News"})
	if got.Title != "Real Headline" {
		t.Errorf("Title = %q", got.Title)
	}

	// Unrelated hyphenated titles are left alone.
	got = Build(miniflux.Entry{Title: "x", URL: "https://a.example/a"}, opengraph.Metadata{Title: "Rust - A Language Tour"})
	if got.Title != "Rust - A Language Tour" {
		t.Errorf("Title = %q", got.Title)
	}
}
