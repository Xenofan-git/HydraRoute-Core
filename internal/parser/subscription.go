package parser

import (
	"fmt"
	"strings"
)

// ParseSubscription accepts either a plain newline-delimited share-link body
// or a Base64-encoded body containing those links.
func subscriptionLinks(source, body string) ([]string, error) {
	if strings.TrimSpace(source) == "" {
		return nil, fmt.Errorf("subscription source is empty")
	}
	body = strings.TrimSpace(body)
	if body == "" {
		return nil, fmt.Errorf("subscription body is empty")
	}
	if !strings.Contains(body, "://") {
		compact := strings.Join(strings.Fields(body), "")
		decoded, err := decodeVMessBase64(compact)
		if err != nil {
			return nil, fmt.Errorf("subscription body is neither links nor valid Base64")
		}
		body = string(decoded)
	}
	links := make([]string, 0)
	for _, line := range strings.Split(strings.ReplaceAll(body, "\r", ""), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !strings.Contains(line, "://") {
			return nil, fmt.Errorf("subscription contains a non-link line")
		}
		links = append(links, line)
	}
	if len(links) == 0 {
		return nil, fmt.Errorf("subscription contains no share links")
	}
	return links, nil
}

// ParseSubscription keeps strict validation for manually supplied sources.
func ParseSubscription(source, body string) ([]ParsedServer, error) {
	links, err := subscriptionLinks(source, body)
	if err != nil {
		return nil, err
	}
	return ParseLinks(source, links)
}

// ParseProviderSubscription isolates unsupported entries in a mixed provider
// list without weakening any individual protocol parser.
func ParseProviderSubscription(source, body string) ([]ParsedServer, int, error) {
	links, err := subscriptionLinks(source, body)
	if err != nil {
		return nil, 0, err
	}
	accepted := make([]ParsedServer, 0, len(links))
	counts := map[string]int{}
	skipped := 0
	for _, link := range links {
		parsed, err := ParseLinks(source, []string{link})
		if err != nil {
			skipped++
			continue
		}
		server := parsed[0]
		server.Key.Nth = counts[server.Name]
		counts[server.Name]++
		accepted = append(accepted, server)
	}
	if len(accepted) == 0 {
		return nil, skipped, fmt.Errorf("subscription contains no supported share links")
	}
	return accepted, skipped, nil
}
