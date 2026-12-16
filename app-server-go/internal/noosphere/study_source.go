package noosphere

import (
	"bytes"
	"context"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/net/html"
)

// Explicit pages and validated catalog hits share the same HTTPS restrictions.
// Queries are allowed only on the three fixed search endpoints below.
func studyURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 1024 || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Path == "" || strings.ContainsAny(u.Path, "\\\r\n\x00") {
		return nil, ErrInvalidInput
	}
	switch u.Host {
	case "go.dev", "pkg.go.dev", "docs.python.org", "developer.mozilla.org", "docs.github.com", "www.rfc-editor.org", "en.wikipedia.org", "zh.wikipedia.org":
		return u, nil
	}
	return nil, ErrInvalidInput
}

// IsGlobalUnicast includes shared, documentation, transition and reserved
// ranges. A public DNS name alone does not make those safe dial targets.
func publicStudyIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Zone() != "" || (ip.Is6() && !netip.MustParsePrefix("2000::/3").Contains(ip)) {
		return false
	}
	for _, block := range []string{
		"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24",
		"198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4",
		"2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20",
	} {
		if netip.MustParsePrefix(block).Contains(ip) {
			return false
		}
	}
	return true
}

func readStudyPage(ctx context.Context, raw string) (string, error) {
	return studyGET(ctx, raw, "")
}

func studyGET(ctx context.Context, raw, query string) (string, error) {
	u, err := studyURL(raw)
	if err != nil {
		return "", err
	}
	if query != "" {
		switch raw {
		case mdnIndex:
			u.RawQuery = "q=" + url.QueryEscape(query) + "&locale=en-US"
		case wikiEN, wikiZH:
			u.RawQuery = "q=" + url.QueryEscape(query) + "&limit=3"
		default:
			return "", ErrInvalidInput
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	// The dialer validates the resolved address actually used for the TLS
	// connection. No system proxy, cookies, authentication or redirects.
	transport := &http.Transport{DisableKeepAlives: true, MaxResponseHeaderBytes: 32768, DialContext: func(_ context.Context, network, addr string) (net.Conn, error) {
		if addr != u.Host+":443" {
			return nil, ErrInvalidInput
		}
		ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", u.Host+".")
		if err != nil {
			return nil, err
		}
		for _, ip := range ips {
			ip = ip.Unmap()
			if !publicStudyIP(ip) {
				continue
			}
			return (&net.Dialer{}).DialContext(ctx, network, net.JoinHostPort(ip.String(), "443"))
		}
		return nil, ErrInvalidInput
	}}
	defer transport.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Astrorder/0.1 (private study; https://github.com/glwlg/astrorder)")
	resp, err := transport.RoundTrip(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", ErrInvalidInput
	}
	if query != "" {
		kind, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
		if err != nil || kind != "application/json" {
			return "", ErrInvalidInput
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, 65537))
		if err != nil || len(data) > 65536 || !utf8.Valid(data) {
			return "", ErrInvalidInput
		}
		return string(data), nil
	}
	return studyPageText(resp.Header.Get("Content-Type"), resp.Body)
}

func studyPageText(contentType string, body io.Reader) (string, error) {
	kind, _, err := mime.ParseMediaType(contentType)
	if err != nil || (kind != "text/plain" && kind != "text/html") {
		return "", ErrInvalidInput
	}
	raw, err := io.ReadAll(io.LimitReader(body, 256<<10))
	if err != nil {
		return "", err
	}
	text := string(raw)
	if kind == "text/html" {
		z := html.NewTokenizer(bytes.NewReader(raw))
		var b strings.Builder
		skip := ""
		for b.Len() < 8192 {
			typ := z.Next()
			if typ == html.ErrorToken {
				break
			}
			switch typ {
			case html.StartTagToken:
				name, _ := z.TagName()
				if skip == "" {
					switch string(name) {
					case "head", "header", "footer", "style", "script", "noscript", "svg", "nav", "template":
						skip = string(name)
					}
				}
			case html.EndTagToken:
				name, _ := z.TagName()
				if string(name) == skip {
					skip = ""
				}
			case html.TextToken:
				if skip == "" {
					b.Write(z.Text())
					b.WriteByte(' ')
				}
			}
		}
		text = b.String()
	}
	text = trimRunes(strings.Join(strings.Fields(text), " "), 1400)
	if text == "" || !utf8.ValidString(text) {
		return "", ErrInvalidInput
	}
	return text, nil
}
