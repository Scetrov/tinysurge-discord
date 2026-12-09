package embed

import (
	"fmt"
	htmlstd "html"
	"net/url"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Scetrov/tinysurge-discord/internal/discord"
	"github.com/Scetrov/tinysurge-discord/internal/miniflux"
	"github.com/Scetrov/tinysurge-discord/internal/opengraph"
	"golang.org/x/net/html"
)

const (
	maxTitleRunes       = 256
	maxDescriptionRunes = 360
	maxFieldValueRunes  = 1024
	maxFooterRunes      = 2048
	maxURLBytes         = 2048
)

// Build combines Miniflux RSS entry data and scraped Open Graph metadata into
// a polished Discord Rich Embed including Title, Source, Link, Author, hero
// image, and brand/theme accent colour.
func Build(entry miniflux.Entry, og opengraph.Metadata) discord.Embed {
	link := firstValidHTTPURL(entry.URL, og.CanonicalURL)
	siteURL := firstValidHTTPURL(entry.Feed.SiteURL, originURL(link))
	linkHost := hostDisplay(link)
	siteHost := hostDisplay(siteURL)

	source := firstNonEmpty(
		cleanText(entry.Feed.Title),
		cleanText(og.SiteName),
		siteHost,
		linkHost,
		"RSS Feed",
	)

	title := firstNonEmpty(
		cleanText(og.Title),
		cleanText(entry.Title),
		source,
	)
	title = stripSiteSuffix(title, cleanText(entry.Title), source, cleanText(og.SiteName), cleanText(entry.Feed.Title), siteHost, linkHost)
	title = truncateRunes(title, maxTitleRunes)

	author := normalizeAuthor(firstNonEmpty(
		cleanText(entry.Author),
		cleanText(og.Author),
	))

	description := firstNonEmpty(
		cleanText(og.Description),
		extractPlainTextFromHTML(entry.Content),
	)
	if strings.EqualFold(description, title) {
		description = ""
	}
	description = truncateWords(description, maxDescriptionRunes)

	imageURL := firstValidHTTPURL(
		og.ImageURL,
		enclosureImageURL(entry.Enclosures),
		firstContentImageURL(entry.Content, firstNonEmpty(link, siteURL)),
	)

	iconURL := sanitizeHTTPURL(og.IconURL)

	var color int
	if og.Color != nil {
		color = *og.Color
	} else {
		color = opengraph.DeterministicColor(firstNonEmpty(siteHost, linkHost, source))
	}

	var fields []discord.EmbedField
	fields = append(fields, discord.EmbedField{
		Name:   "Source",
		Value:  truncateRunes(source, maxFieldValueRunes),
		Inline: true,
	})
	if author != "" {
		fields = append(fields, discord.EmbedField{
			Name:   "Author",
			Value:  truncateRunes(author, maxFieldValueRunes),
			Inline: true,
		})
	}
	if link != "" {
		fields = append(fields, discord.EmbedField{
			Name:   "Link",
			Value:  formatMarkdownLink(link, firstNonEmpty(linkHost, "Read article")),
			Inline: true,
		})
	}

	var footerParts []string
	if entry.Feed.Category != nil {
		if cat := cleanText(entry.Feed.Category.Title); cat != "" && !strings.EqualFold(cat, source) && !strings.EqualFold(cat, "all") {
			footerParts = append(footerParts, cat)
		}
	}
	if entry.ReadingTime > 0 {
		footerParts = append(footerParts, fmt.Sprintf("%d min read", entry.ReadingTime))
	}
	if len(footerParts) == 0 {
		footerParts = append(footerParts, source)
	}

	footer := &discord.EmbedFooter{
		Text:    truncateRunes(strings.Join(footerParts, " • "), maxFooterRunes),
		IconURL: iconURL,
	}

	var ts string
	if !entry.PublishedAt.IsZero() {
		ts = entry.PublishedAt.UTC().Format(time.RFC3339)
	} else if !entry.CreatedAt.IsZero() {
		ts = entry.CreatedAt.UTC().Format(time.RFC3339)
	}

	out := discord.Embed{
		Title:       title,
		Description: description,
		URL:         link,
		Timestamp:   ts,
		Color:       color,
		Footer:      footer,
		Fields:      fields,
	}
	if imageURL != "" {
		out.Image = &discord.EmbedImage{URL: imageURL}
	}

	return out
}

func cleanText(s string) string {
	if s == "" {
		return ""
	}
	unescaped := htmlstd.UnescapeString(s)
	return strings.Join(strings.Fields(unescaped), " ")
}

// normalizeAuthor cleans common RSS 2.0 author formats such as
// "editor@example.com (Jane Doe)" or "Jane Doe <editor@example.com>".
func normalizeAuthor(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}

	// Format: email@example.com (Jane Doe)
	if openIdx := strings.IndexByte(s, '('); openIdx > 0 && strings.HasSuffix(s, ")") {
		prefix := strings.TrimSpace(s[:openIdx])
		inside := strings.TrimSpace(s[openIdx+1 : len(s)-1])
		if strings.Contains(prefix, "@") && inside != "" {
			return inside
		}
	}

	// Format: Jane Doe <email@example.com>
	if openIdx := strings.IndexByte(s, '<'); openIdx > 0 && strings.HasSuffix(s, ">") {
		prefix := strings.TrimSpace(s[:openIdx])
		inside := strings.TrimSpace(s[openIdx+1 : len(s)-1])
		if strings.Contains(inside, "@") && prefix != "" {
			return prefix
		}
	}

	// Bare email address alone: keep local-part only if nothing better, or omit domain.
	return s
}

func extractPlainTextFromHTML(rawHTML string) string {
	if strings.TrimSpace(rawHTML) == "" {
		return ""
	}
	doc, err := html.Parse(strings.NewReader(rawHTML))
	if err != nil {
		return cleanText(rawHTML)
	}

	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if b.Len() > maxDescriptionRunes*4 {
			return
		}
		if n.Type == html.ElementNode {
			switch strings.ToLower(n.Data) {
			case "script", "style", "noscript", "svg", "head":
				return
			case "p", "br", "div", "li", "blockquote", "h1", "h2", "h3", "h4":
				b.WriteByte(' ')
			}
		}
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
			b.WriteByte(' ')
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return cleanText(b.String())
}

func enclosureImageURL(enclosures []miniflux.Enclosure) string {
	for _, enc := range enclosures {
		u := sanitizeHTTPURL(enc.URL)
		if u == "" {
			continue
		}
		mt := strings.ToLower(strings.TrimSpace(enc.MimeType))
		if strings.HasPrefix(mt, "image/") {
			return u
		}
		if parsed, err := url.Parse(u); err == nil {
			switch strings.ToLower(path.Ext(parsed.Path)) {
			case ".jpg", ".jpeg", ".png", ".webp", ".gif":
				return u
			}
		}
	}
	return ""
}

func firstContentImageURL(rawHTML string, baseURLStr string) string {
	if strings.TrimSpace(rawHTML) == "" {
		return ""
	}
	doc, err := html.Parse(strings.NewReader(rawHTML))
	if err != nil {
		return ""
	}
	var base *url.URL
	if baseURLStr != "" {
		base, _ = url.Parse(baseURLStr)
	}

	var found string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if found != "" {
			return
		}
		if n.Type == html.ElementNode && strings.EqualFold(n.Data, "img") {
			for _, a := range n.Attr {
				if strings.EqualFold(a.Key, "src") {
					candidate := strings.TrimSpace(a.Val)
					if base != nil {
						if ref, parseErr := url.Parse(candidate); parseErr == nil {
							candidate = base.ResolveReference(ref).String()
						}
					}
					if valid := sanitizeHTTPURL(candidate); valid != "" {
						found = valid
						return
					}
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return found
}

func sanitizeHTTPURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > maxURLBytes {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return ""
	}
	return u.String()
}

func firstValidHTTPURL(candidates ...string) string {
	for _, c := range candidates {
		if valid := sanitizeHTTPURL(c); valid != "" {
			return valid
		}
	}
	return ""
}

func originURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

func hostDisplay(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
}

func formatMarkdownLink(targetURL, label string) string {
	escapedURL := strings.NewReplacer(
		"(", "%28",
		")", "%29",
		" ", "%20",
	).Replace(targetURL)
	cleanLabel := strings.NewReplacer("[", "", "]", "").Replace(label)
	if cleanLabel == "" {
		cleanLabel = "Read article"
	}
	formatted := fmt.Sprintf("[%s ↗](%s)", cleanLabel, escapedURL)
	if utf8.RuneCountInString(formatted) > maxFieldValueRunes {
		return truncateRunes(targetURL, maxFieldValueRunes)
	}
	return formatted
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	if maxRunes <= 1 {
		return string(runes[:maxRunes])
	}
	return strings.TrimSpace(string(runes[:maxRunes-1])) + "…"
}

func truncateWords(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	if maxRunes <= 1 {
		return string(runes[:maxRunes])
	}
	cut := string(runes[:maxRunes-1])
	if lastSpace := strings.LastIndexByte(cut, ' '); lastSpace > len(cut)/2 {
		cut = cut[:lastSpace]
	}
	cut = strings.TrimRight(cut, " \t.,;:-")
	return cut + "…"
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

var titleSeparators = []string{" - ", " | ", " – ", " — ", " · ", " :: ", " « ", " » "}

// stripSiteSuffix removes a trailing " - Site Name" style suffix that many
// publishers append to their Open Graph titles. A suffix is removed when the
// RSS title is the exact prefix of the title, or when the suffix matches a
// known site/feed name.
func stripSiteSuffix(title, rssTitle string, names ...string) string {
	for _, sep := range titleSeparators {
		idx := strings.LastIndex(title, sep)
		if idx <= 0 {
			continue
		}
		head, tail := strings.TrimSpace(title[:idx]), strings.TrimSpace(title[idx+len(sep):])
		if head == "" {
			continue
		}
		if rssTitle != "" && strings.EqualFold(head, rssTitle) {
			return head
		}
		for _, n := range names {
			if n != "" && strings.EqualFold(tail, n) {
				return head
			}
		}
	}
	return title
}
