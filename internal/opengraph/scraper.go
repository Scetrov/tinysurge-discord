package opengraph

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"

	"golang.org/x/net/html"
)

const maxRedirects = 5

// Metadata holds Open Graph, Twitter Card, and HTML head metadata extracted from an article page.
type Metadata struct {
	Title        string
	Description  string
	ImageURL     string
	SiteName     string
	Author       string
	CanonicalURL string
	IconURL      string
	Color        *int
	ColorRaw     string
}

// ScraperConfig configures an HTTP Open Graph scraper.
type ScraperConfig struct {
	Timeout              time.Duration
	MaxBodyBytes         int64
	AllowPrivateNetworks bool
	UserAgent            string
	Transport            http.RoundTripper
}

// Scraper fetches web pages and extracts Open Graph metadata and colour hints.
type Scraper struct {
	httpClient           *http.Client
	maxBodyBytes         int64
	userAgent            string
	allowPrivateNetworks bool
}

// NewScraper builds a hardened HTTP Scraper with bounded redirects and optional SSRF protection.
func NewScraper(cfg ScraperConfig) *Scraper {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	maxBytes := cfg.MaxBodyBytes
	if maxBytes <= 0 {
		maxBytes = 2 * 1024 * 1024
	}
	ua := strings.TrimSpace(cfg.UserAgent)
	if ua == "" {
		ua = "tinysurge-discord (+https://github.com/Scetrov/tinysurge-discord)"
	}

	rt := cfg.Transport
	if rt == nil {
		dialer := &net.Dialer{
			Timeout:   timeout,
			KeepAlive: 30 * time.Second,
		}
		if !cfg.AllowPrivateNetworks {
			dialer.Control = blockPrivateAddresses
		}
		rt = &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           dialer.DialContext,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          32,
			IdleConnTimeout:       60 * time.Second,
			TLSHandshakeTimeout:   10 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
		}
	}

	client := &http.Client{
		Timeout:   timeout,
		Transport: rt,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return fmt.Errorf("stopped after %d redirects", maxRedirects)
			}
			scheme := strings.ToLower(req.URL.Scheme)
			if scheme != "http" && scheme != "https" {
				return fmt.Errorf("disallowed redirect scheme %q", req.URL.Scheme)
			}
			if !cfg.AllowPrivateNetworks {
				if err := rejectLiteralPrivateHost(req.URL.Hostname()); err != nil {
					return err
				}
			}
			return nil
		},
	}

	return &Scraper{
		httpClient:           client,
		maxBodyBytes:         maxBytes,
		userAgent:            ua,
		allowPrivateNetworks: cfg.AllowPrivateNetworks,
	}
}

// Fetch retrieves targetURL and parses its Open Graph metadata and colour hints.
func (s *Scraper) Fetch(ctx context.Context, targetURL string) (Metadata, error) {
	parsedURL, err := url.Parse(strings.TrimSpace(targetURL))
	if err != nil {
		return Metadata{}, fmt.Errorf("opengraph parse URL: %w", err)
	}
	scheme := strings.ToLower(parsedURL.Scheme)
	if scheme != "http" && scheme != "https" {
		return Metadata{}, fmt.Errorf("opengraph unsupported scheme %q", parsedURL.Scheme)
	}
	if parsedURL.Host == "" {
		return Metadata{}, errors.New("opengraph URL missing host")
	}
	if !s.allowPrivateNetworks {
		if err := rejectLiteralPrivateHost(parsedURL.Hostname()); err != nil {
			return Metadata{}, err
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsedURL.String(), nil)
	if err != nil {
		return Metadata{}, fmt.Errorf("opengraph create request: %w", err)
	}
	req.Header.Set("User-Agent", s.userAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml;q=0.9,*/*;q=0.1")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return Metadata{}, fmt.Errorf("opengraph GET: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return Metadata{}, fmt.Errorf("opengraph HTTP %d", resp.StatusCode)
	}

	if ct := strings.TrimSpace(resp.Header.Get("Content-Type")); ct != "" {
		mediaType, _, parseErr := mime.ParseMediaType(ct)
		if parseErr == nil && !isHTMLMediaType(mediaType) {
			return Metadata{}, fmt.Errorf("opengraph unsupported content-type %q", mediaType)
		}
	}

	finalURL := parsedURL
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL
	}

	limited := io.LimitReader(resp.Body, s.maxBodyBytes)
	return ParseHTML(limited, finalURL)
}

func isHTMLMediaType(mt string) bool {
	switch strings.ToLower(mt) {
	case "text/html", "application/xhtml+xml", "application/xml", "text/xml":
		return true
	default:
		return false
	}
}

type colorCandidate struct {
	color    int
	raw      string
	priority int
}

// ParseHTML parses HTML from r and extracts Open Graph tags, fallbacks, and colour hints.
func ParseHTML(r io.Reader, pageURL *url.URL) (Metadata, error) {
	doc, err := html.Parse(r)
	if err != nil {
		return Metadata{}, fmt.Errorf("opengraph parse HTML: %w", err)
	}

	baseURL := pageURL
	var (
		ogTitle, twitterTitle, htmlTitle         string
		ogDesc, twitterDesc, metaDesc            string
		ogImgSecure, ogImgURL, ogImg, twitterImg string
		linkImgSrc                               string
		ogSiteName, appName                      string
		ogAuthor, metaAuthor, twitterCreator     string
		ogURL, canonicalLink                     string
		appleTouchIcon, stdIcon                  string
		colorCandidates                          []colorCandidate
	)

	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			tag := strings.ToLower(n.Data)
			switch tag {
			case "base":
				if href := strings.TrimSpace(attrVal(n, "href")); href != "" && baseURL == pageURL {
					if resolved := resolveURL(pageURL, href); resolved != nil {
						baseURL = resolved
					}
				}
			case "title":
				if htmlTitle == "" && n.FirstChild != nil && n.FirstChild.Type == html.TextNode {
					htmlTitle = normalizeText(n.FirstChild.Data)
				}
			case "meta":
				content := strings.TrimSpace(attrVal(n, "content"))
				if content == "" {
					break
				}
				keys := collectMetaKeys(n)
				for _, key := range keys {
					switch key {
					case "og:title":
						setFirst(&ogTitle, normalizeText(content))
					case "twitter:title":
						setFirst(&twitterTitle, normalizeText(content))
					case "og:description":
						setFirst(&ogDesc, normalizeText(content))
					case "twitter:description":
						setFirst(&twitterDesc, normalizeText(content))
					case "description":
						setFirst(&metaDesc, normalizeText(content))
					case "og:image:secure_url":
						setFirst(&ogImgSecure, content)
					case "og:image:url":
						setFirst(&ogImgURL, content)
					case "og:image":
						setFirst(&ogImg, content)
					case "twitter:image", "twitter:image:src":
						setFirst(&twitterImg, content)
					case "og:site_name":
						setFirst(&ogSiteName, normalizeText(content))
					case "application-name", "apple-mobile-web-app-title":
						setFirst(&appName, normalizeText(content))
					case "author", "parsely-author", "dc.creator", "dcterms.creator", "byl":
						setFirst(&metaAuthor, normalizeText(content))
					case "article:author":
						if !looksLikeHTTPURL(content) {
							setFirst(&ogAuthor, normalizeText(content))
						}
					case "twitter:creator":
						setFirst(&twitterCreator, normalizeText(content))
					case "og:url":
						setFirst(&ogURL, content)
					case "og:color", "color":
						if c, ok := ParseColor(content); ok {
							colorCandidates = append(colorCandidates, colorCandidate{
								color:    c,
								raw:      content,
								priority: colorPriority(1, c),
							})
						}
					case "theme-color":
						if c, ok := ParseColor(content); ok {
							media := strings.ToLower(attrVal(n, "media"))
							basePrio := 2
							if strings.Contains(media, "dark") {
								basePrio = 1
							} else if strings.Contains(media, "light") {
								basePrio = 3
							}
							colorCandidates = append(colorCandidates, colorCandidate{
								color:    c,
								raw:      content,
								priority: colorPriority(basePrio, c),
							})
						}
					case "msapplication-tilecolor", "msapplication-navbutton-color":
						if c, ok := ParseColor(content); ok {
							colorCandidates = append(colorCandidates, colorCandidate{
								color:    c,
								raw:      content,
								priority: colorPriority(4, c),
							})
						}
					}
				}
			case "link":
				relTokens := strings.Fields(strings.ToLower(attrVal(n, "rel")))
				href := strings.TrimSpace(attrVal(n, "href"))
				if hasToken(relTokens, "canonical") && href != "" {
					setFirst(&canonicalLink, href)
				}
				if hasToken(relTokens, "image_src") && href != "" {
					setFirst(&linkImgSrc, href)
				}
				if hasToken(relTokens, "apple-touch-icon") && href != "" {
					setFirst(&appleTouchIcon, href)
				}
				if hasToken(relTokens, "icon") && href != "" {
					setFirst(&stdIcon, href)
				}
				if hasToken(relTokens, "mask-icon") {
					if maskColor := strings.TrimSpace(attrVal(n, "color")); maskColor != "" {
						if c, ok := ParseColor(maskColor); ok {
							colorCandidates = append(colorCandidates, colorCandidate{
								color:    c,
								raw:      maskColor,
								priority: colorPriority(4, c),
							})
						}
					}
				}
			}
		}

		for child := n.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(doc)

	meta := Metadata{
		Title:       firstNonEmpty(ogTitle, twitterTitle, htmlTitle),
		Description: firstNonEmpty(ogDesc, twitterDesc, metaDesc),
		SiteName:    firstNonEmpty(ogSiteName, appName),
		Author:      firstNonEmpty(metaAuthor, ogAuthor, twitterCreator),
	}

	for _, rawImg := range []string{ogImgSecure, ogImgURL, ogImg, twitterImg, linkImgSrc} {
		if resolved := resolveHTTPURLString(baseURL, rawImg); resolved != "" {
			meta.ImageURL = resolved
			break
		}
	}

	for _, rawCanon := range []string{ogURL, canonicalLink} {
		if resolved := resolveHTTPURLString(baseURL, rawCanon); resolved != "" {
			meta.CanonicalURL = resolved
			break
		}
	}

	for _, rawIcon := range []string{appleTouchIcon, stdIcon} {
		if resolved := resolveHTTPURLString(baseURL, rawIcon); resolved != "" {
			meta.IconURL = resolved
			break
		}
	}

	if len(colorCandidates) > 0 {
		best := colorCandidates[0]
		for _, cand := range colorCandidates[1:] {
			if cand.priority < best.priority {
				best = cand
			}
		}
		chosen := best.color
		meta.Color = &chosen
		meta.ColorRaw = best.raw
	}

	return meta, nil
}

func colorPriority(base int, color int) int {
	if IsNeutralColor(color) {
		return base + 10
	}
	return base
}

func collectMetaKeys(n *html.Node) []string {
	var keys []string
	for _, attrName := range []string{"property", "name", "itemprop"} {
		if v := strings.ToLower(strings.TrimSpace(attrVal(n, attrName))); v != "" {
			keys = append(keys, v)
		}
	}
	return keys
}

func attrVal(n *html.Node, name string) string {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, name) {
			return a.Val
		}
	}
	return ""
}

func hasToken(tokens []string, want string) bool {
	for _, t := range tokens {
		if t == want {
			return true
		}
	}
	return false
}

func setFirst(dst *string, val string) {
	if *dst == "" && val != "" {
		*dst = val
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func normalizeText(s string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
}

func looksLikeHTTPURL(s string) bool {
	lower := strings.ToLower(strings.TrimSpace(s))
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

func resolveURL(base *url.URL, ref string) *url.URL {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil
	}
	u, err := url.Parse(ref)
	if err != nil {
		return nil
	}
	if base != nil {
		return base.ResolveReference(u)
	}
	return u
}

func resolveHTTPURLString(base *url.URL, ref string) string {
	u := resolveURL(base, ref)
	if u == nil {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || u.Host == "" {
		return ""
	}
	return u.String()
}

func rejectLiteralPrivateHost(host string) error {
	host = strings.TrimSpace(host)
	if strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".localhost") {
		return fmt.Errorf("opengraph blocked private/loopback host %q", host)
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if isBlockedIP(addr) {
			return fmt.Errorf("opengraph blocked private/reserved IP %s", addr)
		}
	}
	return nil
}

func blockPrivateAddresses(_ string, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("opengraph dial address %q: %w", address, err)
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return fmt.Errorf("opengraph dial IP %q: %w", host, err)
	}
	if isBlockedIP(addr.Unmap()) {
		return fmt.Errorf("opengraph blocked connection to non-public IP %s", addr.Unmap())
	}
	return nil
}

func isBlockedIP(addr netip.Addr) bool {
	addr = addr.Unmap()
	if !addr.IsValid() ||
		addr.IsLoopback() ||
		addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() ||
		addr.IsMulticast() ||
		addr.IsUnspecified() {
		return true
	}
	// Carrier-Grade NAT (100.64.0.0/10) and Benchmarking (198.18.0.0/15).
	if cgnatPrefix.Contains(addr) || benchmarkPrefix.Contains(addr) {
		return true
	}
	return false
}

var (
	cgnatPrefix     = netip.MustParsePrefix("100.64.0.0/10")
	benchmarkPrefix = netip.MustParsePrefix("198.18.0.0/15")
)
