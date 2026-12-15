package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

//go:embed cacert.pem
var embeddedCA []byte

var fallbackDNS = []string{"223.5.5.5", "119.29.29.29", "8.8.8.8"}

func dnsConfPath() string { return filepath.Join(dataDir, "dns.conf") }

// parseDNSList accepts "nameserver 1.1.1.1", comma or whitespace separated IPs.
func parseDNSList(text string) []string {
	seen := map[string]bool{}
	var out []string
	for _, raw := range strings.Split(text, "\n") {
		line := raw
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		line = strings.TrimSpace(line)
		line = strings.TrimSpace(strings.TrimPrefix(line, "nameserver"))
		for _, tok := range strings.FieldsFunc(line, func(r rune) bool {
			return r == ',' || r == ';' || r == ' ' || r == '\t'
		}) {
			ip := net.ParseIP(tok)
			if ip == nil || ip.IsUnspecified() {
				continue
			}
			s := ip.String()
			if !seen[s] {
				seen[s] = true
				out = append(out, s)
			}
		}
	}
	return out
}

func readDNSFile(path string) []string {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return parseDNSList(string(b))
}

func writeDNSFile(servers []string) error {
	if len(servers) == 0 {
		servers = append([]string{}, fallbackDNS...)
	}
	var b strings.Builder
	b.WriteString("# ZakoAI Proxy KSU DNS servers (managed by module)\n")
	for _, s := range servers {
		b.WriteString("nameserver ")
		b.WriteString(s)
		b.WriteByte('\n')
	}
	return atomicWrite(dnsConfPath(), []byte(b.String()), 0o600)
}

func discoverSystemDNS() []string {
	var servers []string
	servers = append(servers, readDNSFile("/etc/resolv.conf")...)
	// Android connectivity normally keeps the active resolvers in these props.
	for _, prop := range []string{"net.dns1", "net.dns2", "net.dns3", "net.dns4"} {
		ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
		out, err := exec.CommandContext(ctx, "getprop", prop).Output()
		cancel()
		if err != nil {
			continue
		}
		servers = append(servers, parseDNSList(string(out))...)
	}
	servers = append(servers, fallbackDNS...)
	// Deduplicate while keeping order.
	seen := map[string]bool{}
	var unique []string
	for _, s := range servers {
		if !seen[s] {
			seen[s] = true
			unique = append(unique, s)
		}
	}
	return unique
}

// ensureDNSConfig prepares dns.conf used by both the proxy and this helper.
func ensureDNSConfig(cfg Config) {
	servers := parseDNSList(cfg.DNSServers)
	if len(servers) == 0 {
		servers = append(servers, readDNSFile(dnsConfPath())...)
		servers = append(servers, discoverSystemDNS()...)
	}
	seen := map[string]bool{}
	var unique []string
	for _, s := range servers {
		if !seen[s] {
			seen[s] = true
			unique = append(unique, s)
		}
	}
	if len(unique) == 0 {
		unique = append(unique, fallbackDNS...)
	}
	_ = writeDNSFile(unique)
}

func currentDNSServers() []string {
	if v := strings.TrimSpace(os.Getenv("ZAKO_DNS_SERVERS")); v != "" {
		if ips := parseDNSList(v); len(ips) > 0 {
			return ips
		}
	}
	if cfg := loadConfig(); len(parseDNSList(cfg.DNSServers)) > 0 {
		return parseDNSList(cfg.DNSServers)
	}
	if ips := readDNSFile(dnsConfPath()); len(ips) > 0 {
		return ips
	}
	if ips := readDNSFile("/etc/resolv.conf"); len(ips) > 0 {
		return ips
	}
	return append([]string{}, fallbackDNS...)
}

func lookupIPs(ctx context.Context, host string) ([]net.IP, error) {
	host = strings.TrimSuffix(host, ".")
	if ip := net.ParseIP(host); ip != nil {
		return []net.IP{ip}, nil
	}
	if strings.EqualFold(host, "localhost") {
		return []net.IP{net.IPv4(127, 0, 0, 1)}, nil
	}
	var lastErr error
	for _, server := range currentDNSServers() {
		server := server
		resolver := &net.Resolver{
			PreferGo: true,
			Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
				if network == "" {
					network = "udp"
				}
				d := net.Dialer{Timeout: 3 * time.Second}
				return d.DialContext(ctx, network, net.JoinHostPort(server, "53"))
			},
		}
		lctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		addrs, err := resolver.LookupIPAddr(lctx, host)
		cancel()
		if err == nil && len(addrs) > 0 {
			var v4, v6 []net.IP
			for _, a := range addrs {
				if a.IP.To4() != nil {
					v4 = append(v4, a.IP)
				} else {
					v6 = append(v6, a.IP)
				}
			}
			ips := append(v4, v6...)
			if len(ips) > 0 {
				return ips, nil
			}
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("no DNS servers configured")
	}
	return nil, lastErr
}

// newHTTPClient builds an HTTP client that resolves through our own DNS list
// (Android has no /etc/resolv.conf) and trusts the embedded CA bundle.
func newHTTPClient(timeout time.Duration) *http.Client {
	roots, _ := x509.SystemCertPool()
	if roots == nil {
		roots = x509.NewCertPool()
	}
	if len(embeddedCA) > 0 {
		roots.AppendCertsFromPEM(embeddedCA)
	}
	transport := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := lookupIPs(ctx, host)
			if err != nil {
				return nil, fmt.Errorf("DNS %s: %w", host, err)
			}
			var lastErr error
			for _, ip := range ips {
				d := net.Dialer{Timeout: 6 * time.Second, KeepAlive: 30 * time.Second}
				c, err := d.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
				if err == nil {
					return c, nil
				}
				lastErr = err
			}
			return nil, lastErr
		},
		ForceAttemptHTTP2:     true,
		TLSClientConfig:       &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
		IdleConnTimeout:       30 * time.Second,
	}
	return &http.Client{Timeout: timeout, Transport: transport}
}

func httpGetBytes(ctx context.Context, client *http.Client, url string, maxBytes int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "InsuAI-Relay/"+moduleInfo().Version)
	req.Header.Set("Accept", "application/json, application/octet-stream, */*")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("HTTP %d %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	limited := io.LimitReader(resp.Body, maxBytes+1)
	body, err := io.ReadAll(limited)
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > maxBytes {
		return nil, fmt.Errorf("response exceeds %d bytes", maxBytes)
	}
	return body, nil
}

func httpGetJSON(ctx context.Context, client *http.Client, url string, maxBytes int64, out any) error {
	body, err := httpGetBytes(ctx, client, url, maxBytes)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("invalid JSON: %w", err)
	}
	return nil
}
