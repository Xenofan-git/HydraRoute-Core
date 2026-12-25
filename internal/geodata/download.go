package geodata

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/proxy"
)

// Source pins a public HTTPS origin and the expected SHA-256 digest.
type Source struct {
	URL    string
	SHA256 string
}

// Fetch downloads a bounded candidate directly, without following redirects.
func Fetch(ctx context.Context, source Source) ([]byte, error) {
	return FetchWithSOCKS(ctx, source, "")
}

// FetchWithSOCKS uses only the explicitly selected local SOCKS5 listener when
// non-empty. Resolve and pin a public IP locally before either kind of dial;
// never delegate unchecked names to the SOCKS server or fall back to direct.
func FetchWithSOCKS(ctx context.Context, source Source, socksAddr string) ([]byte, error) {
	client, err := publicGeoClient(func(*http.Request, []*http.Request) error { return errors.New("geodata redirects are disabled") }, socksAddr)
	if err != nil {
		return nil, err
	}
	defer client.CloseIdleConnections()
	return fetchVerifiedSource(ctx, source, client)
}

func fetchVerifiedSource(ctx context.Context, source Source, client *http.Client) ([]byte, error) {
	u, err := url.Parse(source.URL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return nil, errors.New("geodata source must be an absolute HTTPS URL")
	}
	if u.Port() != "" && u.Port() != "443" {
		return nil, errors.New("geodata source must use HTTPS port 443")
	}
	want, err := hex.DecodeString(strings.TrimSpace(source.SHA256))
	if err != nil || len(want) != sha256.Size {
		return nil, errors.New("geodata source requires SHA-256 digest")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source.URL, nil)
	if err != nil {
		return nil, err
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("geodata source returned HTTP %d", res.StatusCode)
	}
	if res.ContentLength > MaxBytes {
		return nil, errors.New("geodata download exceeds limit")
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, MaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 || len(data) > MaxBytes {
		return nil, errors.New("geodata download has invalid size")
	}
	actual := sha256.Sum256(data)
	if !strings.EqualFold(hex.EncodeToString(actual[:]), hex.EncodeToString(want)) {
		return nil, errors.New("geodata SHA-256 mismatch")
	}
	return data, nil
}

// Includes special-use ranges for which IsGlobalUnicast alone is insufficient.
var geoSpecialAddresses = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001::/23"), netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
}

func geoPublicIP(ip net.IP) bool {
	a, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	a = a.Unmap()
	if !a.IsGlobalUnicast() || a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() {
		return false
	}
	if a.Is6() && !netip.MustParsePrefix("2000::/3").Contains(a) {
		return false
	}
	for _, p := range geoSpecialAddresses {
		if p.Contains(a) {
			return false
		}
	}
	return true
}

func publicGeoClient(redirect func(*http.Request, []*http.Request) error, socksAddr string) (*http.Client, error) {
	dialer := &net.Dialer{Timeout: 8 * time.Second}
	dial := dialer.DialContext
	if socksAddr != "" {
		host, port, err := net.SplitHostPort(socksAddr)
		n, portErr := strconv.Atoi(port)
		ip := net.ParseIP(host)
		if err != nil || portErr != nil || n < 1024 || n > 65535 || ip == nil || !ip.IsLoopback() {
			return nil, errors.New("GeoData requires a local SOCKS5 profile")
		}
		p, err := proxy.SOCKS5("tcp", socksAddr, nil, dialer)
		if err != nil {
			return nil, errors.New("cannot initialize GeoData SOCKS5")
		}
		pd, ok := p.(proxy.ContextDialer)
		if !ok {
			return nil, errors.New("GeoData SOCKS5 context unavailable")
		}
		dial = pd.DialContext
	}
	transport := &http.Transport{Proxy: nil, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, DisableKeepAlives: true, MaxIdleConns: 0}
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, err
		}
		for _, ip := range ips {
			if !geoPublicIP(ip.IP) {
				return nil, errors.New("non-public geodata source address")
			}
		}
		if len(ips) == 0 {
			return nil, errors.New("geodata source has no addresses")
		}
		return dial(ctx, network, net.JoinHostPort(ips[0].IP.String(), port))
	}
	return &http.Client{Transport: transport, Timeout: 45 * time.Second, CheckRedirect: redirect}, nil
}
