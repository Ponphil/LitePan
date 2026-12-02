package auth

import (
	"context"
	"fmt"
	"time"

	"litepan/internal/domain"
	"litepan/internal/driver"
	"litepan/internal/eventbus"
)

func (s *Service) loadState(ctx context.Context, accountID int64) (*domain.AuthState, error) {
	st, err := s.authStates.Get(ctx, accountID)
	if err == nil {
		if (st.Status == domain.AuthFailed || st.Status == domain.AuthTokenExpired) && st.NextRetryAt.IsZero() {
			ctx, unlock, err := s.lockAccount(ctx, accountID)
			if err != nil {
				return nil, err
			}
			defer unlock()
			st, err = s.authStates.Get(ctx, accountID)
			if err != nil {
				return nil, err
			}
			if (st.Status == domain.AuthFailed || st.Status == domain.AuthTokenExpired) && st.NextRetryAt.IsZero() {
				st.NextRetryAt = s.now().Add(failedRetryCooldown)
				if err := s.authStates.Upsert(ctx, st); err != nil {
					return nil, err
				}
			}
		}
		return st, nil
	}
	if ae, ok := domain.AsAppError(err); ok && ae.Code == domain.CodeNotFound {
		return &domain.AuthState{AccountID: accountID, Status: domain.AuthActive}, nil
	}
	return nil, err
}

// markSuccess 仅在真正刷新或回写凭据时更新 LastRefreshAt。
func (s *Service) markSuccess(ctx context.Context, accountID int64, st *domain.AuthState, refreshed bool) error {
	wasBad := st.Status != domain.AuthActive
	notifyRecovered := wasBad && s.bus != nil
	if notifyRecovered && s.accounts != nil {
		acc, err := s.accounts.Get(ctx, accountID)
		if err != nil {
			return err
		}
		// 保存停用账号可以清理认证状态，但不能因此启动关联任务。
		notifyRecovered = acc.IsActive
	}
	st.Status = domain.AuthActive
	st.ActiveAttempts = 0
	st.PassiveAttempts = 0
	st.DeniedAttempts = 0
	st.LastError = ""
	st.LastFailureKind = ""
	st.NextRetryAt = time.Time{}
	if refreshed {
		st.LastRefreshAt = s.now()
	}
	if err := s.authStates.Upsert(ctx, st); err != nil {
		s.log.Warn("写入认证成功态失败", "account", accountID, "err", err)
		return err
	}
	if notifyRecovered {
		s.bus.Publish(ctx, eventbus.AccountAuthRecovered{AccountID: accountID})
	}
	s.wake()
	return nil
}

// RecoverAccount 在连接验证通过后恢复账号，只补齐缺失的续期时间。
func (s *Service) RecoverAccount(ctx context.Context, accountID int64) error {
	ctx, unlock, err := s.lockAccount(ctx, accountID)
	if err != nil {
		return err
	}
	defer unlock()
	st, err := s.loadState(ctx, accountID)
	if err != nil {
		return err
	}
	if s.accounts != nil && HasCredentials(st) {
		if acc, aerr := s.accounts.Get(ctx, accountID); aerr == nil && acc != nil {
			SeedInitialSchedule(st, acc.DriverType, s.now())
		}
	}
	return s.markSuccess(ctx, accountID, st, false)
}

func (s *Service) handleFailure(ctx context.Context, accountID int64, st *domain.AuthState, outcome driver.RefreshOutcome, caller driver.RefreshCaller, cause error) {
	now := s.now()
	kind := classifyFailureKind(outcome, cause)
	if outcome == driver.RefreshFatal {
		msg := "认证令牌已失效，需要重新授权"
		if cause != nil {
			msg = cause.Error()
		}
		s.toTokenExpired(ctx, accountID, st, msg)
		return
	}
	countFailure := kind == domain.AuthFailureAuth
	if countFailure {
		if caller == driver.CallerActive {
			st.ActiveAttempts++
		} else {
			st.PassiveAttempts++
		}
		if st.ActiveAttempts+st.PassiveAttempts >= activeFailedThreshold {
			msg := "账号认证连续失败，已暂停相关后台任务"
			if cause != nil {
				msg = cause.Error()
			}
			s.toFailed(ctx, accountID, st, msg)
			return
		}
	}
	upstreamDenied := false
	if st.Status == domain.AuthFailed || st.Status == domain.AuthTokenExpired {
		// 已失效账号的每日探测遇到网络故障，仍保持每日一次，不降回每分钟。
		st.NextRetryAt = now.Add(failedRetryCooldown)
	} else {
		st.Status = domain.AuthCooldown
		st.NextRetryAt = now.Add(passiveCooldown)
		if ae, ok := domain.AsAppError(cause); ok {
			switch ae.Code {
			case domain.CodeRateLimited:
				st.NextRetryAt = now.Add(rateLimitedCooldown)
			case domain.CodePermissionDenied:
				upstreamDenied = true
				st.NextRetryAt = now.Add(upstreamDeniedCooldown)
			}
		}
	}
	if countFailure && st.Status == domain.AuthCooldown {
		st.NextRetryAt = now.Add(SteppedCooldown(st.ActiveAttempts + st.PassiveAttempts))
	}
	notifyDenied := false
	if !upstreamDenied {
		st.DeniedAttempts = 0
	} else if st.DeniedAttempts < upstreamDeniedThreshold {
		st.DeniedAttempts++
		notifyDenied = st.DeniedAttempts == upstreamDeniedThreshold
	}
	if cause != nil {
		st.LastError = cause.Error()
	} else {
		st.LastError = "认证刷新失败"
	}
	st.LastFailureKind = kind
	if err := s.authStates.Upsert(ctx, st); err != nil {
		s.log.Warn("写入认证失败态失败", "account", accountID, "err", err)
	} else if notifyDenied && s.bus != nil {
		name, _ := s.accountLabel(ctx, accountID)
		s.bus.Publish(context.WithoutCancel(ctx), eventbus.NotificationCreated{
			Level:     "warning",
			Category:  "auth",
			Title:     "存储账号访问持续被拒绝",
			Message:   fmt.Sprintf("「%s」的认证检查已连续 %d 次被网盘拒绝。LitePan 将继续自动重试，请检查账号在网盘端是否可用。", name, upstreamDeniedThreshold),
			AccountID: accountID,
		})
	}
	s.wake()
}

func (s *Service) toTokenExpired(ctx context.Context, accountID int64, st *domain.AuthState, msg string) {
	changed := st.Status != domain.AuthTokenExpired
	st.Status = domain.AuthTokenExpired
	st.DeniedAttempts = 0
	st.LastError = msg
	st.LastFailureKind = domain.AuthFailureAuth
	st.NextRetryAt = s.now().Add(failedRetryCooldown)
	if err := s.authStates.Upsert(ctx, st); err != nil {
		s.log.Warn("写入 Token 过期态失败", "account", accountID, "err", err)
	}
	if changed {
		s.publishFailed(ctx, accountID, msg, true)
	}
	s.wake()
}

func (s *Service) toFailed(ctx context.Context, accountID int64, st *domain.AuthState, msg string) {
	changed := st.Status != domain.AuthFailed
	st.Status = domain.AuthFailed
	st.DeniedAttempts = 0
	st.LastError = msg
	st.LastFailureKind = domain.AuthFailureAuth
	st.NextRetryAt = s.now().Add(failedRetryCooldown)
	if err := s.authStates.Upsert(ctx, st); err != nil {
		s.log.Warn("写入认证失败终态失败", "account", accountID, "err", err)
	}
	if changed {
		s.publishFailed(ctx, accountID, msg, false)
	}
	s.wake()
}

func (s *Service) publishFailed(ctx context.Context, accountID int64, reason string, fatal bool) {
	if s.bus == nil {
		return
	}
	s.bus.Publish(ctx, eventbus.AccountAuthFailed{
		AccountID: accountID,
		Reason:    reason,
		Fatal:     fatal,
	})
}

func authBlocked(st *domain.AuthState, now time.Time) error {
	if !st.NextRetryAt.IsZero() && !now.Before(st.NextRetryAt) {
		return nil
	}
	switch st.Status {
	case domain.AuthTokenExpired:
		return domain.Errorf(domain.CodeAuthExpired, "账号认证令牌已失效，需要重新授权")
	case domain.AuthFailed:
		return domain.Errorf(domain.CodeAuthExpired, "账号认证已失效，请稍后重试或重新授权")
	case domain.AuthCooldown:
		if !st.NextRetryAt.IsZero() && now.Before(st.NextRetryAt) {
			remaining := int(st.NextRetryAt.Sub(now).Seconds())
			if remaining < 1 {
				remaining = 1
			}
			if st.LastFailureKind != domain.AuthFailureAuth {
				return domain.Errorf(domain.CodeDriverError, "认证服务暂时不可用，%d 秒后允许重试", remaining)
			}
			return domain.Errorf(domain.CodeAuthExpired, "账号认证处于冷却期，剩余 %d 秒后允许再次尝试", remaining)
		}
	}
	return nil
}
