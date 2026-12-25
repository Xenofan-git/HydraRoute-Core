package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"time"

	"hydraroute.local/core/internal/tproxy"
)

type tproxyAgentCall func(context.Context, tproxy.AgentRequest) (tproxy.AgentResponse, error)
type tproxyView struct {
	Available        bool               `json:"available"`
	Enabled          bool               `json:"enabled"`
	Prepared         bool               `json:"prepared"`
	RecoveryPossible bool               `json:"recovery_possible,omitempty"`
	Config           *tproxy.Config     `json:"config,omitempty"`
	Networks         []tproxy.LANChoice `json:"networks"`
	SharedSOCKS      string             `json:"shared_socks,omitempty"`
	SharedSOCKSPort  uint16             `json:"shared_socks_port,omitempty"`
	Error            string             `json:"error,omitempty"`
}

// Only the managed transparent compiler can create this reserved inbound.
// Preserve the opt-in across restarts/rebuilds when a native helper is absent
// or temporarily unreachable; don't silently drop an existing fail-closed path.
func preparedTProxy(data []byte) bool {
	var doc struct {
		Inbounds []struct {
			Tag string `json:"tag"`
		} `json:"inbounds"`
	}
	if json.Unmarshal(data, &doc) != nil {
		return false
	}
	for _, i := range doc.Inbounds {
		if i.Tag == tproxy.InboundTag {
			return true
		}
	}
	return false
}
func (s *Server) initTProxy(opts Options) {
	if s.supervisor != nil {
		if b, e := s.supervisor.SnapshotConfig(); e == nil {
			s.transparentProxy = preparedTProxy(b)
		}
	}
	if opts.NativeTProxy && !opts.ContainerMode {
		s.tproxyCall = tproxy.CallAgent
	}
	// Root state is the authority on interception. Preserve a prepared listener
	// if status fails; startup never attempts to install/remove host rules.
	if s.tproxyCall != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if r, e := s.tproxyCall(ctx, tproxy.AgentRequest{Method: "status"}); e == nil && r.Enabled {
			s.transparentProxy = true
		}
	}
}
func (s *Server) tproxyStatusLocked(ctx context.Context) tproxyView {
	result := tproxyView{Prepared: s.transparentProxy, Networks: tproxy.DiscoverLANs()}
	if s.routingStore != nil {
		if c, found, e := s.routingStore.Load(); e == nil && found && c.Enabled {
			host := c.Listen
			if host == "" {
				host = "127.0.0.1"
			}
			result.SharedSOCKS = net.JoinHostPort(host, strconv.Itoa(int(c.Port)))
			result.SharedSOCKSPort = c.Port
		}
	}
	if s.tproxyCall == nil {
		result.Error = "Нативный помощник TProxy не установлен или не поддерживается в этой среде"
		return result
	}
	r, e := s.tproxyCall(ctx, tproxy.AgentRequest{Method: "status"})
	if e != nil {
		result.Error = e.Error()
		result.RecoveryPossible = true
		return result
	}
	result.Available = r.Available && r.OK
	result.Enabled = r.Enabled
	result.Config = r.Config
	if result.Enabled && !result.Prepared {
		result.Error = "Перехват активен, но вход Xray не подготовлен; требуется восстановление конфигурации"
	}
	return result
}
func (s *Server) tproxyHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		if !validLocalReadRequest(r) {
			writeError(w, http.StatusForbidden, "local request required")
			return
		}
		if !s.trySubscriptionOperation(w, r) {
			return
		}
		defer s.opMu.Unlock()
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		writeJSON(w, http.StatusOK, s.tproxyStatusLocked(ctx))
	case http.MethodPut:
		if !validLocalJSONRequest(r) {
			writeError(w, http.StatusForbidden, "local same-origin JSON request required")
			return
		}
		var input tproxy.Config
		if e := decodeStrictJSON(w, r, &input, tproxy.MaxAgentRequest); e != nil {
			writeError(w, http.StatusBadRequest, "invalid TProxy configuration")
			return
		}
		if !s.trySubscriptionOperation(w, r) {
			return
		}
		defer s.opMu.Unlock()
		if s.tproxyCall == nil || s.supervisor == nil || s.routingStore == nil {
			writeError(w, http.StatusServiceUnavailable, "Нативный помощник TProxy недоступен")
			return
		}
		if s.rejectInvalidSubscriptionState(w) {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 110*time.Second)
		defer cancel()
		if e := s.setTProxyLocked(ctx, input); e != nil {
			writeError(w, http.StatusConflict, e.Error())
			return
		}
		writeJSON(w, http.StatusOK, s.tproxyStatusLocked(ctx))
	default:
		methodNotAllowed(w)
	}
}
func (s *Server) setTProxyLocked(ctx context.Context, input tproxy.Config) error {
	if !input.Enabled {
		// A pending root transaction may refuse status. Disable is also
		// the explicit recovery operation; require a positive OFF result.
		result, e := s.tproxyCall(ctx, tproxy.AgentRequest{Method: "disable"})
		if e != nil {
			return e
		}
		if !result.OK || result.Enabled {
			return fmt.Errorf("Не подтверждено отключение TProxy")
		}
		if !s.transparentProxy {
			return nil
		}
		// The host guard is off. Remove the loopback-only inbound from the
		// managed config; a failed refresh cannot re-enable interception.
		s.transparentProxy = false
		if _, e = s.refreshProfilesCachedLocked(ctx); e != nil {
			s.transparentProxy = true
			return fmt.Errorf("Перехват отключён, но обновить вход Xray не удалось: %w", e)
		}
		return nil
	}
	status, e := s.tproxyCall(ctx, tproxy.AgentRequest{Method: "status"})
	if e != nil {
		return e
	}
	if !status.Available || !status.OK {
		return fmt.Errorf("Нативный помощник TProxy недоступен")
	}
	c, e := tproxy.Normalize(input)
	if e != nil {
		return e
	}
	if status.Enabled {
		if status.Config != nil && *status.Config == c && s.transparentProxy {
			return nil
		}
		return fmt.Errorf("Сначала отключите текущий TProxy")
	}
	routing, found, e := s.routingStore.Load()
	if e != nil || !found || !routing.Enabled {
		return fmt.Errorf("Включите общие правила маршрутизации SOCKS5 перед TProxy")
	}
	if !s.supervisor.Status().Running {
		return fmt.Errorf("Сначала запустите Xray")
	}
	if _, e = s.tproxyCall(ctx, tproxy.AgentRequest{Method: "preflight", Config: &c}); e != nil {
		return e
	}
	previous := s.transparentProxy
	s.transparentProxy = true
	if _, e = s.refreshProfilesCachedLocked(ctx); e != nil {
		s.transparentProxy = previous
		return e
	}
	// Xray must be listening before requesting host interception. No SOCKS
	// hop is used; direct transparent ingress binds its own loopback port.
	ready := false
	for i := 0; i < 5; i++ {
		if !s.supervisor.Status().Running {
			break
		}
		dialer := net.Dialer{Timeout: 300 * time.Millisecond}
		if conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(tproxy.Port))); err == nil {
			conn.Close()
			ready = true
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(200 * time.Millisecond):
		}
	}
	// Use a fresh bounded context to roll back the managed listener even
	// when the original HTTP request was cancelled during helper activation.
	rollback := func() error {
		s.transparentProxy = previous
		rb, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		_, err := s.refreshProfilesCachedLocked(rb)
		return err
	}
	if !ready {
		if err := rollback(); err != nil {
			return fmt.Errorf("Вход TProxy не готов; откат конфигурации Xray не завершён: %w", err)
		}
		return fmt.Errorf("Вход TProxy Xray не прослушивается; настройка отменена")
	}
	if _, e = s.tproxyCall(ctx, tproxy.AgentRequest{Method: "enable", Config: &c}); e != nil {
		// Ambiguous failure may mean nft interception already exists. Only
		// remove the prepared inbound if the independent root agent confirms OFF.
		probe, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		actual, check := s.tproxyCall(probe, tproxy.AgentRequest{Method: "status"})
		cancel()
		if check == nil && actual.OK && !actual.Enabled {
			if rb := rollback(); rb != nil {
				return fmt.Errorf("TProxy не включён, откат Xray не завершён: %w", rb)
			}
		} else if check == nil && actual.Enabled && actual.Config != nil && *actual.Config == c {
			return nil
		}
		return fmt.Errorf("Не удалось подтвердить включение TProxy: %w", e)
	}
	s.recordEvent("info", "runtime", "tproxy_enabled", "Native TProxy interception enabled")
	return nil
}
