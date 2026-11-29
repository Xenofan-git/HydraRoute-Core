package api

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
)

func (s *Server) pendingSubscriptionRecovery() error {
	if s.stateDir == "" {
		return nil
	}
	if _, err := os.Lstat(filepath.Join(s.stateDir, subscriptionTxnName)); !os.IsNotExist(err) {
		return fmt.Errorf("Незавершённая транзакция подписок: требуется восстановление Core")
	}
	return nil
}

func (s *Server) rejectSubscriptionRecovery(w http.ResponseWriter) bool {
	if err := s.pendingSubscriptionRecovery(); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return true
	}
	return false
}

// Call only with opMu held. A pending transition is a prepared configuration
// generation: unrelated rebuilds must not silently discard its reserve.
func (s *Server) rejectSubscriptionMutation(w http.ResponseWriter) bool {
	if err := s.pendingSubscriptionRecovery(); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return true
	}
	pending, err := s.activeHandoffs()
	if err != nil {
		writeError(w, http.StatusConflict, "Не удалось проверить состояние перехода подписок")
		return true
	}
	if len(pending) > 0 {
		writeError(w, http.StatusConflict, "Переход подписки сохраняет резерв. Можно обновить подписку или изменить фильтры и выбор серверов профиля.")
		return true
	}
	return false
}

// HTTP operations never queue behind a provider download, validation or restart.
// Return a bounded conflict response; the caller can retry or cancel normally.
func (s *Server) trySubscriptionOperation(w http.ResponseWriter, r *http.Request) bool {
	if err := r.Context().Err(); err != nil {
		writeError(w, http.StatusRequestTimeout, "Request cancelled")
		return false
	}
	if !s.opMu.TryLock() {
		writeError(w, http.StatusConflict, "Другая операция уже выполняется; повторите позже")
		return false
	}
	return true
}

// DNS updates patch only the DNS section of the prepared generation. A
// validated retained fallback must survive, but incomplete transactions and
// inconsistent handoff metadata still prohibit the operation. Call with opMu.
func (s *Server) rejectDNSMutation(w http.ResponseWriter) bool {
	if s.rejectSubscriptionRecovery(w) {
		return true
	}
	if _, err := s.activeHandoffs(); err != nil {
		writeError(w, http.StatusConflict, "Не удалось проверить состояние перехода подписок")
		return true
	}
	return false
}
