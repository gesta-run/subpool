package responsesws

import (
	"context"
	"log/slog"
	"slices"
	"time"

	"github.com/coder/websocket"
	"github.com/gesta-run/subpool/internal/domain"
)

func (s *responsesWSSession) retryNativeLimitedTurn(turn *responsesWSTurn, failedUpstream *websocket.Conn, limitKind responsesWSLimitKind) bool {
	s.hub.upstreamFailures.Add(1)
	s.mu.Lock()
	failedAccount := s.account
	ownsSwitch := s.native && s.upstream == failedUpstream && !s.nativeSwitching
	retrySafe := ownsSwitch && turn != nil && !turn.finished && !turn.continuation && !turn.forwarded && s.pending == 1
	if ownsSwitch {
		s.nativeSwitching = true
	}
	attempted := []string{failedAccount.ID}
	if turn != nil && len(turn.attempted) > 0 {
		attempted = append([]string(nil), turn.attempted...)
	}
	s.mu.Unlock()

	slog.Warn("provider WebSocket limit received", "account_id", failedAccount.ID, "api_key_id", s.keyID, "limit_kind", limitKind)
	if limitKind == responsesWSLimitQuota {
		_ = s.hub.backend.RoutingStore().SetProviderUsageAllowed(s.ctx, failedAccount.ID, false)
	} else if limitKind == responsesWSLimitOverloaded {
		s.recordNativeOverload(failedAccount.ID)
	} else {
		retryAt := s.hub.backend.Now().Add(time.Minute)
		_ = s.hub.backend.RoutingStore().UpdateProviderStatus(s.ctx, failedAccount.ID, domain.AccountCoolingDown, &retryAt)
	}
	next, err := s.hub.backend.RoutingStore().ReassignAPIKey(s.ctx, s.keyID, s.poolID, attempted)
	if err != nil || !retrySafe {
		return false
	}

	for len(attempted) < maxProviderAttempts {
		if slices.Contains(attempted, next.ID) {
			break
		}
		attempted = append(attempted, next.ID)
		s.mu.Lock()
		turn.attempted = append([]string(nil), attempted...)
		s.mu.Unlock()
		if next.Provider != "" && next.Provider != domain.ProviderCodex {
			break
		}
		conn, account, retry, requestErr := s.dialCodex(next, turn.model)
		if requestErr == nil {
			payload, payloadErr := s.hub.backend.NormalizeCodexRequest(turn.raw, account)
			if payloadErr != nil {
				_ = conn.CloseNow()
				s.hub.backend.RecordHealthFailure(s.ctx, account.ID, "websocket_request_normalization_failed")
			} else if !s.hub.reserveAccountTurn(account.ID) {
				_ = conn.CloseNow()
			} else {
				if !s.transferNativeAccount(turn, failedUpstream, conn, account) {
					s.hub.releaseAccountTurn(account.ID)
					_ = conn.CloseNow()
					return false
				}
				writeCtx, cancel := context.WithTimeout(s.ctx, responsesWSWriteTimeout)
				writeErr := conn.Write(writeCtx, websocket.MessageText, payload)
				cancel()
				if writeErr == nil {
					s.finishNativeSwitch()
					_ = failedUpstream.CloseNow()
					slog.Info("provider WebSocket turn failed over", "from_account_id", failedAccount.ID, "to_account_id", account.ID, "api_key_id", s.keyID)
					return true
				}
				_ = failedUpstream.CloseNow()
				_ = conn.CloseNow()
				s.hub.upstreamFailures.Add(1)
				s.hub.backend.RecordHealthFailure(s.ctx, account.ID, "websocket_write_failed")
				s.sendError(turn.streamID, "provider_error", "provider WebSocket failover failed")
				s.close(websocket.StatusInternalError, "upstream write failed")
				return true
			}
		}
		if requestErr != nil && !retry || len(attempted) >= maxProviderAttempts {
			break
		}
		next, err = s.hub.backend.RoutingStore().ReassignAPIKey(s.ctx, s.keyID, s.poolID, attempted)
		if err != nil {
			break
		}
	}
	return false
}

func (s *responsesWSSession) transferNativeAccount(turn *responsesWSTurn, failed, replacement *websocket.Conn, account domain.ProviderAccount) bool {
	s.mu.Lock()
	if s.closed || !s.native || !s.nativeSwitching || s.upstream != failed || turn.finished || turn.forwarded || s.pending != 1 {
		s.mu.Unlock()
		return false
	}
	previousID := turn.accountID
	s.account = account
	s.upstream = replacement
	turn.accountID = account.ID
	s.mu.Unlock()
	s.hub.releaseAccountTurn(previousID)
	return true
}

func (s *responsesWSSession) finishNativeSwitch() {
	s.mu.Lock()
	s.nativeSwitching = false
	s.mu.Unlock()
}
