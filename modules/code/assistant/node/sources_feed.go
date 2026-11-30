package assistantnode

import (
	"context"
	"crypto/sha256"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

var feedBlockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2001:db8::/32"),
}

func isFeedBlockedIP(ip netip.Addr) bool {
	for _, p := range feedBlockedPrefixes {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// Resolve and dial the same address. An explicitly entered LAN address may use
// HTTP. DNS answers for other feeds must remain public on each new connection.
func dialFeed(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	literal, _ := netip.ParseAddr(host)
	for _, ip := range addrs {
		ip = ip.Unmap()
		if !ip.IsGlobalUnicast() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || isFeedBlockedIP(ip) || (ip.IsPrivate() && ip != literal.Unmap()) {
			return nil, errors.New("feed destination address is not permitted")
		}
	}
	var dialer net.Dialer
	for _, ip := range addrs {
		conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if dialErr == nil {
			return conn, nil
		}
		err = dialErr
	}
	if err == nil {
		err = errors.New("feed hostname has no addresses")
	}
	return nil, err
}

var feedClient = &http.Client{Timeout: sourceRequestTimeout, Transport: &http.Transport{DialContext: dialFeed, IdleConnTimeout: 30 * time.Second, MaxIdleConns: 8, ForceAttemptHTTP2: true}, CheckRedirect: func(req *http.Request, via []*http.Request) error {
	if len(via) > 5 || req.URL.User != nil || !strings.EqualFold(req.URL.Host, via[0].URL.Host) || req.URL.Scheme != via[0].URL.Scheme {
		return http.ErrUseLastResponse
	}
	return nil
}}

func pollFeed(ctx context.Context, host native.Host, src assistant.ProjectSource, now time.Time) ([]assistant.TriageItem, assistant.SourceCursor, error) {
	cursor := src.Cursor
	u, err := url.Parse(src.FeedURL)
	if err != nil || u.User != nil || u.Hostname() == "" || u.Fragment != "" {
		return nil, cursor, errors.New("invalid feed URL")
	}
	ip, _ := netip.ParseAddr(u.Hostname())
	if u.Scheme != "https" && !(u.Scheme == "http" && ip.IsPrivate() && src.Account == (protocol.ConnectorAccountID{})) {
		return nil, cursor, errors.New("feed requires HTTPS or an explicit private LAN address")
	}
	headers := conditionalHeaders(cursor.ETag, cursor.LastModified, "application/rss+xml, application/atom+xml, application/xml, text/xml")
	var resp native.HTTPResponse
	if src.Account != (protocol.ConnectorAccountID{}) {
		resp, err = connectorHTTPWithTimeout(ctx, host, src.Account, native.HTTPRequest{Method: http.MethodGet, URL: u.String(), Headers: headers})
	} else {
		req, e := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if e != nil {
			return nil, cursor, e
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		r, e := feedClient.Do(req)
		if e != nil {
			return nil, cursor, errors.New("feed request failed")
		}
		defer r.Body.Close()
		resp.StatusCode, resp.Headers = r.StatusCode, r.Header
		if r.StatusCode == 200 {
			resp.Body, err = io.ReadAll(io.LimitReader(r.Body, (2<<20)+1))
		}
	}
	if err != nil {
		return nil, cursor, err
	}
	if resp.StatusCode == 304 {
		return nil, cursor, nil
	}
	if resp.StatusCode != 200 {
		return nil, cursor, fmt.Errorf("feed returned HTTP %d", resp.StatusCode)
	}
	if len(resp.Body) > 2<<20 {
		return nil, cursor, errors.New("feed exceeds 2 MiB")
	}
	items, err := decodeFeed(src, resp.Body, now)
	if err != nil {
		return nil, cursor, err
	}
	cursor.ETag, cursor.LastModified = resp.Headers.Get("ETag"), resp.Headers.Get("Last-Modified")
	return items, cursor, nil
}

func decodeFeed(src assistant.ProjectSource, body []byte, now time.Time) ([]assistant.TriageItem, error) {
	var feed struct {
		XMLName xml.Name
		Items   []struct {
			GUID        string `xml:"guid"`
			Link        string `xml:"link"`
			Title       string `xml:"title"`
			Description string `xml:"description"`
			PubDate     string `xml:"pubDate"`
			Author      string `xml:"author"`
		} `xml:"channel>item"`
		Entries []struct {
			ID      string `xml:"id"`
			Title   string `xml:"title"`
			Summary string `xml:"summary"`
			Updated string `xml:"updated"`
			Name    string `xml:"author>name"`
			Links   []struct {
				Rel  string `xml:"rel,attr"`
				Href string `xml:"href,attr"`
			} `xml:"link"`
		} `xml:"entry"`
	}
	var entries []engineeringItem
	if err := xml.Unmarshal(body, &feed); err != nil {
		return nil, errors.New("invalid feed XML")
	}
	switch feed.XMLName.Local {
	case "feed":
		for _, r := range feed.Entries {
			var link string
			for _, l := range r.Links {
				if l.Rel == "" || l.Rel == "alternate" {
					link = l.Href
					break
				}
			}
			entries = append(entries, engineeringItem{id: r.ID, title: r.Title, link: link, summary: r.Summary, updated: r.Updated, author: r.Name})
		}
	case "rss":
		for _, r := range feed.Items {
			at := r.PubDate
			for _, layout := range []string{time.RFC1123Z, time.RFC1123, time.RFC822Z, time.RFC822} {
				if dt, e := time.Parse(layout, at); e == nil {
					at = dt.Format(time.RFC3339)
					break
				}
			}
			entries = append(entries, engineeringItem{id: r.GUID, title: r.Title, link: r.Link, summary: r.Description, updated: at, author: r.Author})
		}
	default:
		return nil, errors.New("expected RSS or Atom feed")
	}
	var items []assistant.TriageItem
	for _, e := range entries {
		if e.id == "" {
			e.id = e.link
		}
		if e.id == "" {
			continue
		}
		if e.title == "" {
			e.title = e.id
		}
		e.id = fmt.Sprintf("%x", sha256.Sum256([]byte(e.id)))
		e.kind = "entry"
		if item, ok := e.triage(src, now); ok {
			items = append(items, item)
			if len(items) == assistant.MaxProjectTriageItems {
				break
			}
		}
	}
	return items, nil
}
