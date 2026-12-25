package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/text/unicode/norm"
	"os"
	"path/filepath"
	"strings"

	"hydraroute.local/core/internal/compiler"
	"hydraroute.local/core/internal/parser"
	"hydraroute.local/core/internal/profiles"
	"hydraroute.local/core/internal/state"
)

type ProfileInput struct {
	ID                 string             `json:"id"`
	Enabled            bool               `json:"enabled"`
	Listen             string             `json:"listen,omitempty"`
	Port               uint16             `json:"port"`
	Strategy           string             `json:"strategy,omitempty"`
	OutboundInterface  string             `json:"outbound_interface,omitempty"`
	MuxEnabled         bool               `json:"mux_enabled,omitempty"`
	DPIBypass          compiler.DPIBypass `json:"dpi_bypass,omitempty"`
	FilterKeep         string             `json:"filter_keep,omitempty"`
	FilterExclude      string             `json:"filter_exclude,omitempty"`
	AutoUpdateEnabled  bool               `json:"auto_update_enabled,omitempty"`
	AutoUpdateInterval int                `json:"auto_update_interval,omitempty"`
	Fallback           ProfileFallback    `json:"-"`
	Picked             []string           `json:"picked,omitempty"`
	Excluded           []string           `json:"excluded,omitempty"`
}

type ProfileRequest struct {
	Source               string         `json:"source"`
	Profile              ProfileInput   `json:"profile"`
	Links                []string       `json:"links,omitempty"`
	Subscription         string         `json:"subscription,omitempty"`
	SubscriptionURL      string         `json:"subscription_url,omitempty"`
	ProviderSubscription bool           `json:"-"`
	SelectionOverride    *state.Profile `json:"-"`
}

type SubscriptionRequest struct {
	TransparentProxy                bool                      `json:"-"` // internal managed gateway policy only
	Source                          string                    `json:"source,omitempty"`
	Profile                         ProfileInput              `json:"profile,omitempty"`
	Links                           []string                  `json:"links,omitempty"`
	Subscription                    string                    `json:"subscription,omitempty"`
	SubscriptionURL                 string                    `json:"subscription_url,omitempty"`
	Profiles                        []ProfileRequest          `json:"profiles,omitempty"`
	Routing                         *compiler.RoutingConfig   `json:"-"`
	DNS                             *compiler.DNSConfig       `json:"-"`
	L7Sniffing                      compiler.L7SniffingConfig `json:"-"`
	ObservatoryProbeIntervalSeconds int                       `json:"-"`
}

type CompileResult struct {
	Config       []byte
	ProfileCount int
	NodeCount    int
}

type PreviewNode struct {
	Key          parser.ServerKey `json:"key"`
	Name         string           `json:"name"`
	Protocol     string           `json:"protocol"`
	Transport    string           `json:"transport,omitempty"`
	Host         string           `json:"host,omitempty"`
	Picked       bool             `json:"picked"`
	Excluded     bool             `json:"excluded"`
	Filtered     bool             `json:"filtered"`
	ReferenceURI string           `json:"-"`
}

type ProfilePreview struct {
	ProfileID           string             `json:"profile_id"`
	SourceID            string             `json:"source_id"`
	PickMode            string             `json:"pick_mode"`
	AutoUpdateEnabled   bool               `json:"auto_update_enabled"`
	AutoUpdateInterval  int                `json:"auto_update_interval"`
	AutoUpdateAvailable bool               `json:"auto_update_available"`
	FilterKeep          string             `json:"filter_keep"`
	FilterExclude       string             `json:"filter_exclude"`
	FilterAvailable     bool               `json:"filter_available"`
	MuxCompatible       bool               `json:"mux_compatible"`
	Nodes               []PreviewNode      `json:"nodes"`
	SkippedLinks        int                `json:"skipped_links,omitempty"`
	MissingPicked       []parser.ServerKey `json:"missing_picked,omitempty"`
	MissingExcluded     []parser.ServerKey `json:"missing_excluded,omitempty"`
}

// filterWords mirrors HRweb 1.68.0: LF/CRLF-delimited, trimmed, case-insensitive
// substring terms; blank lines and # comments are ignored.
// Normalize only comparisons; stored labels and selection identities remain exact.
func normalizeFilterText(value string) string {
	value = norm.NFC.String(strings.ToLower(value))
	value = strings.Map(func(r rune) rune {
		switch r {
		case '\uFE0E', '\uFE0F', '\u200B', '\uFEFF':
			return -1
		}
		return r
	}, value)
	return strings.Join(strings.Fields(value), " ")
}

func filterWords(raw string) []string {
	var out []string
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		word := normalizeFilterText(line)
		if word == "" || strings.HasPrefix(word, "#") {
			continue
		}
		out = append(out, word)
	}
	return out
}

// Flag emoji filter terms also match the country code or country name in a node label.
// Ordinary text terms retain the original substring matching semantics.
func filterTermMatches(name, term string) bool {
	if strings.Contains(name, term) {
		return true
	}
	// ISO 3166-1 flags work for every proxy protocol and every country.
	for code, names := range allCountryNames {
		if term != countryEmoji(code) {
			continue
		}
		for _, alias := range names {
			alias = strings.ToLower(alias)
			if strings.Contains(alias, " ") {
				if strings.Contains(name, alias) {
					return true
				}
			} else {
				for _, token := range strings.FieldsFunc(name, func(r rune) bool { return !((r >= 'a' && r <= 'z') || (r >= 'а' && r <= 'я') || r == 'ё') }) {
					if token == alias {
						return true
					}
				}
			}
		}
		for _, token := range strings.FieldsFunc(name, func(r rune) bool { return !(r >= 'a' && r <= 'z') }) {
			if token == code {
				return true
			}
		}
		return false
	}
	aliases := map[string][]string{
		"🇷🇺": {"ru", "russia", "россия", "москва", "moscow"}, "🇩🇪": {"de", "germany", "германия"}, "🇵🇱": {"pl", "poland", "польша"}, "🇳🇴": {"no", "norway", "норвегия"}, "🇳🇱": {"nl", "netherlands", "нидерланды", "голландия", "амстердам"}, "🇫🇮": {"fi", "finland", "финляндия"}, "🇸🇪": {"se", "sweden", "швеция"}, "🇱🇻": {"lv", "latvia", "латвия"}, "🇪🇪": {"ee", "estonia", "эстония"}, "🇫🇷": {"fr", "france", "франция"}, "🇪🇸": {"es", "spain", "испания"}, "🇮🇹": {"it", "italy", "италия"}, "🇹🇷": {"tr", "turkey", "турция"}, "🇺🇸": {"us", "usa", "сша"}, "🇯🇵": {"jp", "japan", "япония"}, "🇬🇧": {"gb", "uk", "britain", "великобритания"}, "🇸🇬": {"sg", "singapore", "сингапур"}, "🇰🇿": {"kz", "kazakhstan", "казахстан"}, "🇨🇿": {"cz", "czechia", "чехия"}, "🇨🇭": {"ch", "switzerland", "швейцария"}, "🇦🇹": {"at", "austria", "австрия"},
	}
	for flag, words := range aliases {
		if term != flag {
			continue
		}
		for _, word := range words {
			if len([]rune(word)) <= 2 {
				for _, token := range strings.FieldsFunc(name, func(r rune) bool { return !(r >= 'a' && r <= 'z') }) {
					if token == word {
						return true
					}
				}
			} else if strings.Contains(name, word) {
				return true
			}
		}
		return false
	}
	return false
}

func serverFiltered(name string, keep, exclude string, direct bool) bool {
	if direct {
		return false
	}
	lower := normalizeFilterText(name)
	keeps, excludes := filterWords(keep), filterWords(exclude)
	if len(keeps) > 0 {
		matched := false
		for _, word := range keeps {
			if filterTermMatches(lower, word) {
				matched = true
				break
			}
		}
		if !matched {
			return true
		}
	}
	for _, word := range excludes {
		if filterTermMatches(lower, word) {
			return true
		}
	}
	return false
}

// PreviewProfile fetches/parses one encrypted profile source and returns only
// credential-free server identities plus reconciled selection metadata. Raw
// outbounds, links, subscription URLs and credentials never leave this layer.
func PreviewProfile(ctx context.Context, profile profiles.Profile, stateDir string) (ProfilePreview, error) {
	return previewProfile(ctx, profile, stateDir, true)
}

// PreviewProfileCached builds a preview only from locally stored profile data.
// It is intended for polling/status paths, which must never refetch a remote
// subscription as a side effect of reading Observatory measurements.
func PreviewProfileCached(ctx context.Context, profile profiles.Profile, stateDir string) (ProfilePreview, error) {
	return previewProfile(ctx, profile, stateDir, false)
}

func previewProfile(ctx context.Context, profile profiles.Profile, stateDir string, allowFetch bool) (ProfilePreview, error) {
	if err := profiles.Validate(profile); err != nil {
		return ProfilePreview{}, fmt.Errorf("invalid stored profile")
	}
	var servers []parser.ParsedServer
	skippedLinks := 0
	var err error
	switch {
	case profile.SubscriptionURL != "":
		body := profile.CachedSubscription
		if body == "" {
			if !allowFetch {
				return ProfilePreview{}, fmt.Errorf("subscription cache is empty; refresh the subscription first")
			}
			body, err = parser.FetchSubscription(ctx, profile.SubscriptionURL)
		}
		if err == nil {
			servers, skippedLinks, err = parser.ParseProviderSubscription(profile.SourceID, body)
		}
	case profile.Subscription != "":
		servers, err = parser.ParseSubscription(profile.SourceID, profile.Subscription)
	default:
		servers, err = parser.ParseLinks(profile.SourceID, profile.Links)
	}
	if err != nil {
		return ProfilePreview{}, fmt.Errorf("profile source preview failed")
	}
	selection := state.Profile{ID: profile.ID, SourceID: profile.SourceID, PickMode: "auto"}
	if stateDir != "" {
		saved, loadErr := LoadSelection(stateDir, profile.ID)
		if loadErr == nil {
			if saved.SourceID != profile.SourceID {
				return ProfilePreview{}, fmt.Errorf("saved selection does not match profile/source")
			}
			selection = saved
		} else if !os.IsNotExist(loadErr) {
			return ProfilePreview{}, fmt.Errorf("cannot load saved selection state")
		}
	}
	reconciled, reconcileErr := state.Reconcile(selection, servers)
	if reconcileErr != nil && !errors.Is(reconcileErr, state.ErrNoAvailablePickedNodes) {
		return ProfilePreview{}, fmt.Errorf("saved selection reconciliation failed")
	}
	picked := make(map[string]bool, len(reconciled.Picked))
	for _, key := range reconciled.Picked {
		picked[key] = true
	}
	excluded := make(map[string]bool, len(reconciled.Excluded))
	for _, key := range reconciled.Excluded {
		excluded[key] = true
	}
	muxCompatible := true
	muxNodeCount := 0
	out := ProfilePreview{ProfileID: profile.ID, SourceID: profile.SourceID, PickMode: selection.PickMode, AutoUpdateEnabled: profile.AutoUpdateEnabled, AutoUpdateInterval: profile.AutoUpdateInterval, AutoUpdateAvailable: profile.SubscriptionURL != "", FilterKeep: profile.FilterKeep, FilterExclude: profile.FilterExclude, FilterAvailable: profile.SubscriptionURL != "" || profile.Subscription != "", Nodes: make([]PreviewNode, 0, len(servers)), MissingPicked: reconciled.MissingPicked, MissingExcluded: reconciled.MissingExcluded}
	for _, server := range servers {
		key := server.CompilerKey()
		selected := picked[key] || (selection.PickMode == "auto" && !excluded[key])
		if selected && !excluded[key] && !serverFiltered(server.Name, profile.FilterKeep, profile.FilterExclude, len(profile.Links) > 0 && profile.Subscription == "" && profile.SubscriptionURL == "" || server.Key.Source == "direct") {
			muxNodeCount++
			if !compiler.SupportsMuxOutbound(server.Outbound) {
				muxCompatible = false
			}
		}
		directSource := len(profile.Links) > 0 && profile.Subscription == "" && profile.SubscriptionURL == ""
		filtered := serverFiltered(server.Name, profile.FilterKeep, profile.FilterExclude, directSource || server.Key.Source == "direct")
		var outbound struct {
			Protocol       string `json:"protocol"`
			StreamSettings struct {
				Network string `json:"network"`
			} `json:"streamSettings"`
			Settings struct {
				VNext []struct {
					Address string `json:"address"`
				} `json:"vnext"`
				Servers []struct {
					Address string `json:"address"`
				} `json:"servers"`
			} `json:"settings"`
		}
		_ = json.Unmarshal(server.Outbound, &outbound)
		host := ""
		if len(outbound.Settings.VNext) > 0 {
			host = outbound.Settings.VNext[0].Address
		}
		if host == "" && len(outbound.Settings.Servers) > 0 {
			host = outbound.Settings.Servers[0].Address
		}
		// XDrive has no directly dialled server; do not report the URI placeholder as an ICMP target.
		if outbound.StreamSettings.Network == "xdrive" {
			host = ""
		}
		out.Nodes = append(out.Nodes, PreviewNode{Key: server.Key, Name: server.Name, Protocol: outbound.Protocol, Transport: outbound.StreamSettings.Network, Host: host, Picked: picked[key] || (selection.PickMode == "auto" && !excluded[key]), Excluded: excluded[key], Filtered: filtered, ReferenceURI: server.ReferenceURI})
	}
	out.MuxCompatible = muxNodeCount > 0 && muxCompatible
	out.SkippedLinks = skippedLinks
	return out, nil
}

// CompileSubscriptions parses links or securely fetches subscription URLs,
// applies persisted selections (when present), and compiles isolated profiles.
// State filenames are derived only from validated profile IDs; callers cannot
// supply filesystem paths through the API.
type ProfileFailure struct {
	ProfileID string `json:"profile_id"`
	Reason    string `json:"reason"`
}

type RefreshError struct {
	Failures []ProfileFailure `json:"failures"`
}

func (e *RefreshError) Error() string {
	parts := make([]string, 0, len(e.Failures))
	for _, failure := range e.Failures {
		parts = append(parts, fmt.Sprintf("%s: %s", failure.ProfileID, failure.Reason))
	}
	return "one or more profile sources failed; previous config was preserved: " + strings.Join(parts, "; ")
}

func CompileSubscriptions(ctx context.Context, req SubscriptionRequest, stateDir string) (CompileResult, error) {
	inputs := req.Profiles
	if len(inputs) > 0 {
		if req.Source != "" || req.Profile.ID != "" || len(req.Links) > 0 || req.Subscription != "" || req.SubscriptionURL != "" {
			return CompileResult{}, fmt.Errorf("use either profiles or the legacy single-profile fields, not both")
		}
	} else {
		inputs = []ProfileRequest{{Source: req.Source, Profile: req.Profile, Links: req.Links, Subscription: req.Subscription, SubscriptionURL: req.SubscriptionURL}}
	}
	compiledProfiles := make([]compiler.Profile, 0, len(inputs))
	failures := make([]ProfileFailure, 0)
	nodeCount := 0
	for _, input := range inputs {
		id := input.Profile.ID
		fail := func(reason string) { failures = append(failures, ProfileFailure{ProfileID: id, Reason: reason}) }
		if err := state.Validate(state.State{Version: state.CurrentVersion, Profiles: []state.Profile{{ID: id, SourceID: input.Source, PickMode: "auto"}}}); err != nil {
			fail("invalid profile/source identity")
			continue
		}
		profile := compiler.Profile{ID: id, Enabled: input.Profile.Enabled, Listen: input.Profile.Listen, Port: input.Profile.Port, Strategy: input.Profile.Strategy, OutboundInterface: input.Profile.OutboundInterface, MuxEnabled: input.Profile.MuxEnabled, DPIBypass: input.Profile.DPIBypass, Picked: input.Profile.Picked, Excluded: input.Profile.Excluded}
		if !profile.Enabled {
			compiledProfiles = append(compiledProfiles, profile)
			continue
		}
		if (input.Subscription != "" || input.SubscriptionURL != "") && len(input.Links) > 0 {
			fail("ambiguous source input")
			continue
		}
		if input.Subscription != "" && input.SubscriptionURL != "" {
			fail("ambiguous source input")
			continue
		}
		if len(profile.Picked) > 0 || len(profile.Excluded) > 0 {
			fail("inline selection is unsupported; use /v1/selections")
			continue
		}
		var servers []parser.ParsedServer
		var parseErr error
		switch {
		case input.SubscriptionURL != "":
			body, fetchErr := parser.FetchSubscription(ctx, input.SubscriptionURL)
			if fetchErr != nil {
				fail("subscription fetch failed")
				continue
			}
			servers, _, parseErr = parser.ParseProviderSubscription(input.Source, body)
		case input.Subscription != "" && input.ProviderSubscription:
			servers, _, parseErr = parser.ParseProviderSubscription(input.Source, input.Subscription)
		case input.Subscription != "":
			servers, parseErr = parser.ParseSubscription(input.Source, input.Subscription)
		default:
			servers, parseErr = parser.ParseLinks(input.Source, input.Links)
		}
		if parseErr != nil {
			fail("subscription parsing failed")
			continue
		}
		if stateDir != "" {
			if dirInfo, dirErr := os.Lstat(stateDir); dirErr == nil {
				if !dirInfo.IsDir() || dirInfo.Mode().Perm()&0077 != 0 {
					fail("selection state directory is not private")
					continue
				}
			} else if !os.IsNotExist(dirErr) {
				fail("cannot inspect selection state directory")
				continue
			}
			var stored state.State
			var loadErr error
			if input.SelectionOverride != nil {
				stored = state.State{Version: state.CurrentVersion, Profiles: []state.Profile{*input.SelectionOverride}}
				loadErr = state.Validate(stored)
			} else {
				stored, loadErr = state.Load(filepath.Join(stateDir, id+".json"))
			}
			if loadErr == nil {
				var saved *state.Profile
				for j := range stored.Profiles {
					if stored.Profiles[j].ID == id {
						saved = &stored.Profiles[j]
						break
					}
				}
				if saved == nil || saved.SourceID != input.Source {
					fail("saved selection does not match profile/source")
					continue
				}
				selection, reconcileErr := state.Reconcile(*saved, servers)
				if reconcileErr != nil && !(errors.Is(reconcileErr, state.ErrNoAvailablePickedNodes) && saved.PickMode == "manual" && len(saved.Picked) == 0) {
					fail("saved selection reconciliation failed")
					continue
				}
				profile.Picked, profile.Excluded = selection.Picked, selection.Excluded
				profile.ManualSelection = saved.PickMode == "manual"
			} else if !os.IsNotExist(loadErr) {
				fail("cannot load saved selection state")
				continue
			}
		}
		// Keep the persisted manual selection intact. The compiler receives
		// only identities that survive the subscription filters.
		allowed := make(map[string]bool, len(servers))
		for _, server := range servers {
			if !serverFiltered(server.Name, input.Profile.FilterKeep, input.Profile.FilterExclude, len(input.Links) > 0 || server.Key.Source == "direct") {
				allowed[server.CompilerKey()] = true
			}
		}
		hadPicked := len(profile.Picked) > 0
		restrict := func(keys []string) []string {
			result := make([]string, 0, len(keys))
			for _, key := range keys {
				if allowed[key] {
					result = append(result, key)
				}
			}
			return result
		}
		profile.Picked = restrict(profile.Picked)
		profile.Excluded = restrict(profile.Excluded)
		if (hadPicked && len(profile.Picked) == 0) || (len(servers) > 0 && len(allowed) == 0) {
			fail("filters leave no selected servers; previous configuration retained")
			continue
		}
		profile.FallbackKey = chooseFallbackKey(servers, input.Profile, profile, len(input.Links) > 0)
		for _, server := range servers {
			if serverFiltered(server.Name, input.Profile.FilterKeep, input.Profile.FilterExclude, len(input.Links) > 0 || server.Key.Source == "direct") {
				continue
			}
			profile.Nodes = append(profile.Nodes, compiler.Node{Key: server.CompilerKey(), Outbound: server.CompilerOutbound()})
		}
		nodeCount += len(profile.Nodes)
		compiledProfiles = append(compiledProfiles, profile)
	}
	if len(failures) > 0 {
		return CompileResult{}, &RefreshError{Failures: failures}
	}
	compiled, err := compiler.Compile(compiler.CompileRequest{Profiles: compiledProfiles, TransparentProxy: req.TransparentProxy, Routing: req.Routing, DNS: req.DNS, L7Sniffing: req.L7Sniffing, ObservatoryProbeIntervalSeconds: req.ObservatoryProbeIntervalSeconds})
	if err != nil {
		return CompileResult{}, err
	}
	return CompileResult{Config: compiled, ProfileCount: len(compiledProfiles), NodeCount: nodeCount}, nil
}

// SaveSelection creates or replaces the single profile's credential-free state.
func SaveSelection(stateDir string, profile state.Profile) error {
	if stateDir == "" {
		return fmt.Errorf("selection state directory is not configured")
	}
	if err := state.Validate(state.State{Version: state.CurrentVersion, Profiles: []state.Profile{profile}}); err != nil {
		return err
	}
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		return fmt.Errorf("create selection state directory: %w", err)
	}
	info, err := os.Lstat(stateDir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return fmt.Errorf("selection state directory must be private")
	}
	return state.Save(filepath.Join(stateDir, profile.ID+".json"), state.State{Version: state.CurrentVersion, Profiles: []state.Profile{profile}})
}

func LoadSelection(stateDir, profileID string) (state.Profile, error) {
	if stateDir == "" {
		return state.Profile{}, fmt.Errorf("selection state directory is not configured")
	}
	dirInfo, dirErr := os.Lstat(stateDir)
	if dirErr != nil {
		return state.Profile{}, dirErr
	}
	if !dirInfo.IsDir() || dirInfo.Mode().Perm()&0077 != 0 {
		return state.Profile{}, fmt.Errorf("selection state directory must be private")
	}
	if err := state.Validate(state.State{Version: state.CurrentVersion, Profiles: []state.Profile{{ID: profileID, SourceID: "placeholder", PickMode: "auto"}}}); err != nil {
		return state.Profile{}, err
	}
	stored, err := state.Load(filepath.Join(stateDir, profileID+".json"))
	if err != nil {
		return state.Profile{}, err
	}
	if len(stored.Profiles) != 1 || stored.Profiles[0].ID != profileID {
		return state.Profile{}, fmt.Errorf("selection state profile mismatch")
	}
	return stored.Profiles[0], nil
}

// DeleteSelection removes a profile's private selection state after validating
// its identifier and the containing directory/file permissions.
func DeleteSelection(stateDir, profileID string) error {
	if stateDir == "" {
		return nil
	}
	if err := state.Validate(state.State{Version: state.CurrentVersion, Profiles: []state.Profile{{ID: profileID, SourceID: "placeholder", PickMode: "auto"}}}); err != nil {
		return err
	}
	info, err := os.Lstat(stateDir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return fmt.Errorf("selection state directory must be private")
	}
	path := filepath.Join(stateDir, profileID+".json")
	fileInfo, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !fileInfo.Mode().IsRegular() || fileInfo.Mode().Perm()&0077 != 0 {
		return fmt.Errorf("selection state file must be regular and private")
	}
	return os.Remove(path)
}
