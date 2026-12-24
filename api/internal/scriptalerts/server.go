package scriptalerts

import (
	"net/netip"
	"net/url"
	"strings"
)

// Server is where the addresses are served: APP_URL's origin, and what stops
// a sender from reaching it.
type Server struct {
	Origin string `json:"origin"` // "https://trade.example.com"; "" when APP_URL is no web address
	// Problem is "" when nothing in the address itself is in the way, else
	// unset | local (this machine) | private (a home or office network), which stop every sender, or
	// ipv6 | port (not 80 or 443), which stop TradingView.
	Problem string `json:"problem"`
	HTTPS   bool   `json:"https"` // OpenMarket asks for it
}

// localNames are suffixes only a private network resolves.
var localNames = []string{".local", ".lan", ".home", ".internal", ".intranet", ".home.arpa", ".localdomain", ".corp", ".test"}

var carrierNAT = netip.MustParsePrefix("100.64.0.0/10") // also a VPN's own addresses

// serverOf judges appURL by its text alone.
// ponytail: no DNS lookup, so a public name that points at a private or IPv6-only
// address passes here; the first real alert, or its absence, tells.
func serverOf(appURL string) Server {
	u, err := url.Parse(strings.TrimSpace(appURL))
	if err != nil || u.Hostname() == "" || u.Scheme != "http" && u.Scheme != "https" {
		return Server{Problem: "unset"}
	}
	s := Server{Origin: u.Scheme + "://" + u.Host, HTTPS: u.Scheme == "https"}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	ip, err := netip.ParseAddr(host)
	ip = ip.Unmap()
	private := err != nil && !strings.Contains(host, ".")
	for _, suffix := range localNames {
		private = private || strings.HasSuffix(host, suffix)
	}
	switch {
	case host == "localhost", strings.HasSuffix(host, ".localhost"), err == nil && (ip.IsLoopback() || ip.IsUnspecified()):
		s.Problem = "local"
	case private, err == nil && (ip.IsPrivate() || ip.IsLinkLocalUnicast() || carrierNAT.Contains(ip)):
		s.Problem = "private"
	case err == nil && ip.Is6():
		s.Problem = "ipv6"
	case u.Port() != "" && u.Port() != "80" && u.Port() != "443":
		s.Problem = "port"
	}
	return s
}
