package api

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"hydraroute.local/core/internal/parser"
	"net/http"
	"strings"
	"time"

	"hydraroute.local/core/internal/compiler"
	"hydraroute.local/core/internal/profiles"
	"hydraroute.local/core/internal/service"
	"hydraroute.local/core/internal/xrayapi"
)

type profileMonitorRow struct {
	ID              string       `json:"id"`
	Enabled         bool         `json:"enabled"`
	Input           string       `json:"input"`
	State           string       `json:"state"`
	Total           int          `json:"total"`
	Eligible        int          `json:"eligible"`
	Alive           int          `json:"alive"`
	Offline         int          `json:"offline"`
	Unknown         int          `json:"unknown"`
	Stale           int          `json:"stale"`
	AverageDelayMS  *float64     `json:"average_delay_ms,omitempty"`
	LastMeasurement *time.Time   `json:"last_measurement,omitempty"`
	CurrentName     string       `json:"current_name,omitempty"`
	CurrentKind     string       `json:"current_kind,omitempty"`
	AppliedPool     bool         `json:"applied_pool,omitempty"`
	Handoff         *handoffView `json:"handoff,omitempty"`
	SkippedLinks    int          `json:"skipped_links,omitempty"`
}

// Aggregate only selected, non-filtered pool members. Cached measurements
// never count as live; no probes, provider fetches or cache writes occur here.
func summarizeProfileMonitor(p profiles.Profile, preview service.ProfilePreview, live bool, byTag map[string]xrayapi.OutboundStatus, cached map[string]xrayapi.OutboundStatus, candidates []string) profileMonitorRow {
	row := profileMonitorRow{ID: p.ID, Enabled: p.Enabled, Input: "links", State: "waiting", Total: len(preview.Nodes), SkippedLinks: preview.SkippedLinks}
	if p.SubscriptionURL != "" {
		row.Input = "url"
	} else if p.Subscription != "" {
		row.Input = "inline"
	}
	nodes := eligibleObservatoryNodes(preview)
	row.Eligible = len(nodes)
	if !p.Enabled {
		row.State = "disabled"
		live = false
	} else if !live {
		row.State = "unavailable"
	} else if len(nodes) == 0 {
		row.State = "empty"
	}
	var last int64
	var sum float64
	delays := 0
	for _, node := range nodes {
		keyBytes, _ := json.Marshal(node.Key)
		key := string(keyBytes)
		tag := compiler.OutboundTag(p.ID, key)
		if st, ok := byTag[tag]; live && ok && !st.Stale && st.LastTryTime > 0 {
			if st.Alive {
				row.Alive++
				if st.DelayMS >= 0 {
					sum += float64(st.DelayMS)
					delays++
				}
			} else {
				row.Offline++
			}
			if st.LastTryTime > last {
				last = st.LastTryTime
			}
		} else if st, ok := cached[key]; ok && st.Tag == tag && st.LastTryTime > 0 {
			row.Stale++
		} else {
			row.Unknown++
		}
	}
	if live && len(nodes) > 0 {
		if row.Alive+row.Offline > 0 {
			row.State = "measured"
		}
		if len(nodes) == 1 {
			row.CurrentName = nodes[0].Name
			row.CurrentKind = "configured"
		} else {
			_, row.CurrentName = resolveBalancerCandidate(p.ID, nodes, candidates)
			if row.CurrentName != "" {
				row.CurrentKind = "candidate"
			}
		}
	}
	if last > 0 {
		at := time.Unix(last, 0).UTC()
		row.LastMeasurement = &at
	}
	if delays > 0 {
		mean := sum / float64(delays)
		row.AverageDelayMS = &mean
	}
	return row
}

// Read only exact compiler-generated selector tags from the prepared config.
func appliedMonitorPools(data []byte) map[string][]string {
	var cfg struct {
		Outbounds []struct {
			Tag string `json:"tag"`
		} `json:"outbounds"`
		Routing struct {
			Balancers []struct {
				Tag      string   `json:"tag"`
				Selector []string `json:"selector"`
			} `json:"balancers"`
		} `json:"routing"`
	}
	if json.Unmarshal(data, &cfg) != nil {
		return nil
	}
	known := make(map[string]bool, len(cfg.Outbounds))
	for _, out := range cfg.Outbounds {
		known[out.Tag] = true
	}
	pools := make(map[string][]string)
	for _, b := range cfg.Routing.Balancers {
		if !strings.HasPrefix(b.Tag, "hr_bal_") {
			continue
		}
		id := strings.TrimPrefix(b.Tag, "hr_bal_")
		prefix := "hr_" + id + "_"
		seen := map[string]bool{}
		for _, tag := range b.Selector {
			if !known[tag] || seen[tag] || !strings.HasPrefix(tag, prefix) || len(tag) != len(prefix)+12 {
				continue
			}
			if _, err := hex.DecodeString(strings.TrimPrefix(tag, prefix)); err != nil {
				continue
			}
			seen[tag] = true
			pools[id] = append(pools[id], tag)
		}
	}
	return pools
}

func (s *Server) summarizeAppliedMonitor(p profiles.Profile, tags []string, live bool, byTag map[string]xrayapi.OutboundStatus, candidates []string) profileMonitorRow {
	row := summarizeProfileMonitor(p, service.ProfilePreview{}, false, nil, nil, nil)
	row.AppliedPool = true
	row.Eligible = len(tags)
	if !p.Enabled {
		row.State = "disabled"
		live = false
	} else if live {
		row.State = "waiting"
	}
	names := map[string]string{}
	// The saved selection contains stable identities, not raw subscription links.
	if selection, err := service.LoadSelection(s.stateDir, p.ID); err == nil && selection.SourceID == p.SourceID {
		for _, key := range selection.Picked {
			raw, _ := json.Marshal(key)
			names[compiler.OutboundTag(p.ID, string(raw))] = key.Name
		}
	}
	cachedByTag := map[string]xrayapi.OutboundStatus{}
	s.probeMu.RLock()
	for key, st := range s.probeCache[p.ID] {
		if st.Tag != compiler.OutboundTag(p.ID, key) {
			continue
		}
		cachedByTag[st.Tag] = st
		if names[st.Tag] == "" {
			var identity parser.ServerKey
			if json.Unmarshal([]byte(key), &identity) == nil && identity.Source == p.SourceID {
				names[st.Tag] = identity.Name
			}
		}
	}
	s.probeMu.RUnlock()
	var last int64
	var sum float64
	delays := 0
	for _, tag := range tags {
		if st, ok := byTag[tag]; live && ok && !st.Stale && st.LastTryTime > 0 {
			if st.Alive {
				row.Alive++
				if st.DelayMS >= 0 {
					sum += float64(st.DelayMS)
					delays++
				}
			} else {
				row.Offline++
			}
			if st.LastTryTime > last {
				last = st.LastTryTime
			}
		} else if st, ok := cachedByTag[tag]; ok && st.LastTryTime > 0 {
			row.Stale++
		} else {
			row.Unknown++
		}
		if live && len(candidates) > 0 && tag == candidates[len(candidates)-1] && names[tag] != "" {
			row.CurrentName = names[tag]
			row.CurrentKind = "candidate"
		}
	}
	if live && len(tags) == 1 && names[tags[0]] != "" {
		row.CurrentName = names[tags[0]]
		row.CurrentKind = "configured"
	}
	if row.Alive+row.Offline > 0 {
		row.State = "measured"
	}
	if last > 0 {
		at := time.Unix(last, 0).UTC()
		row.LastMeasurement = &at
	}
	if delays > 0 {
		mean := sum / float64(delays)
		row.AverageDelayMS = &mean
	}
	return row
}

func (s *Server) profileMonitor(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	if !validLocalReadRequest(r) {
		writeError(w, http.StatusForbidden, "local request required")
		return
	}
	rows := make([]profileMonitorRow, 0)
	if s.profileStore == nil {
		writeJSON(w, http.StatusOK, map[string]any{"profiles": rows})
		return
	}
	items, err := s.profileStore.ListProfiles()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "cannot load profile monitor metadata")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	byTag := make(map[string]xrayapi.OutboundStatus)
	running := s.supervisor != nil && s.supervisor.Status().Running
	var applied map[string][]string
	appliedLoaded := false
	live := false
	if running && len(items) > 0 {
		statuses, e := xrayapi.GetOutboundStatus(ctx, s.observatoryAPIAddress())
		if e == nil {
			live = true
			for _, st := range statuses {
				byTag[st.Tag] = st
			}
		}
	}
	for _, p := range items {
		preview, e := service.PreviewProfileCached(ctx, p, s.stateDir)
		if e != nil {
			if !appliedLoaded {
				appliedLoaded = true
				if s.supervisor != nil {
					if data, e := s.supervisor.SnapshotConfig(); e == nil {
						applied = appliedMonitorPools(data)
					}
				}
			}
			if tags := applied[p.ID]; len(tags) > 0 && p.Enabled {
				var candidates []string
				if live && len(tags) > 1 {
					candidateCtx, done := context.WithTimeout(ctx, 500*time.Millisecond)
					candidates, _ = xrayapi.GetBalancerPrincipleTargetTags(candidateCtx, s.observatoryAPIAddress(), "hr_bal_"+p.ID)
					done()
				}
				rows = append(rows, s.summarizeAppliedMonitor(p, tags, live, byTag, candidates))
			} else {
				row := summarizeProfileMonitor(p, service.ProfilePreview{}, false, nil, nil, nil)
				row.State = "source_unavailable"
				rows = append(rows, row)
			}
			continue
		}
		nodes := eligibleObservatoryNodes(preview)
		var candidates []string
		if live && p.Enabled && len(nodes) > 1 {
			candidateCtx, done := context.WithTimeout(ctx, 500*time.Millisecond)
			candidates, _ = xrayapi.GetBalancerPrincipleTargetTags(candidateCtx, s.observatoryAPIAddress(), "hr_bal_"+p.ID)
			done()
		}
		rows = append(rows, summarizeProfileMonitor(p, preview, live, byTag, s.cachedProbeStatuses(p.ID, nodes), candidates))
	}
	views := s.handoffViews(live, byTag)
	for i := range rows {
		rows[i].Handoff = views[rows[i].ID]
		if h := rows[i].Handoff; h != nil && h.UsingFallback {
			rows[i].CurrentName = h.Name
			rows[i].CurrentKind = "reserve"
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"profiles": rows})
}
