package quota

import (
	"context"
	"time"

	"modles/internal/domain"
	"modles/internal/store"
)

// Service 负责预算校验与预授权编排。
type Service struct {
	st *store.Store
}

func New(st *store.Store) *Service {
	return &Service{st: st}
}

type ReserveInput struct {
	RequestID      string
	AccountID      int64
	KeyID          int64
	BindingID      int64
	SiteID         int64
	ReserveCost    int64 // 按上游成本价算出的预授权金额（用于 global/site 维度）
	WalletHold     int64 // Conservative prepaid hold, independent of budget estimates.
	ReserveCharged int64 // 按对外售价算出的预授权金额（用于 account/key/binding 维度）
	ReserveTokens  int64 // 预估总 token（用于 unit=tokens 的预算维度）
	Prepaid        bool  // 账户是否预付费模式（走余额预扣，按对外售价扣）
	Now            time.Time
}

// Reserve 对所有命中本请求的预算维度做原子预授权。
// 预付费 Key 还会在同一事务里预扣余额。
// 任一维度超限返回 *store.BudgetExceededError / *store.BalanceExceededError。
// 价格口径：global/site 维度按上游成本价，account/key/binding 维度按对外售价。
func (s *Service) Reserve(ctx context.Context, in ReserveInput) error {
	if in.Now.IsZero() {
		in.Now = time.Now()
	}
	budgets, err := s.st.ApplicableBudgets(ctx, in.AccountID, in.KeyID, in.BindingID, in.SiteID)
	if err != nil {
		return err
	}
	var bal *store.BalanceRule
	if in.Prepaid {
		bal = &store.BalanceRule{AccountID: in.AccountID, Amount: max(in.ReserveCharged, in.WalletHold)}
	}
	if len(budgets) == 0 && bal == nil {
		return nil
	}
	rules := make([]store.BudgetRule, 0, len(budgets))
	for _, b := range budgets {
		if b.LimitMicro <= 0 {
			continue // 未设置上限视为不限
		}
		unit := b.Unit
		if unit == "" {
			unit = domain.BudgetUnitMicro
		}
		var amount int64
		if unit == domain.BudgetUnitTokens {
			amount = in.ReserveTokens
		} else {
			amount = in.ReserveCharged
			if b.Scope == domain.ScopeGlobal || b.Scope == domain.ScopeSite {
				amount = in.ReserveCost
			}
		}
		if amount < 0 {
			amount = 0
		}
		rules = append(rules, store.BudgetRule{
			BudgetID:   b.ID,
			Scope:      b.Scope,
			ScopeID:    b.ScopeID,
			PeriodKey:  store.PeriodKey(b.Period, in.Now),
			Unit:       unit,
			LimitMicro: b.LimitMicro,
			Amount:     amount,
		})
	}
	return s.st.Reserve(ctx, in.RequestID, rules, bal)
}

// SiteOverBudget 判断某个站点当前周期是否已经用完预算（选路时提前跳过它）。
func (s *Service) SiteOverBudget(ctx context.Context, siteID int64, now time.Time) bool {
	if now.IsZero() {
		now = time.Now()
	}
	budgets, err := s.st.ApplicableBudgets(ctx, 0, 0, 0, siteID)
	if err != nil {
		return false
	}
	for _, b := range budgets {
		if b.Scope != domain.ScopeSite || b.ScopeID != siteID || b.LimitMicro <= 0 {
			continue
		}
		usedMicro, reservedMicro, usedTokens, reservedTokens, err := s.st.CounterValuesAll(ctx, b.Scope, b.ScopeID, store.PeriodKey(b.Period, now))
		if err != nil {
			continue
		}
		if b.Unit == domain.BudgetUnitTokens {
			if usedTokens >= b.LimitMicro || reservedTokens >= b.LimitMicro-usedTokens {
				return true
			}
		} else if usedMicro >= b.LimitMicro || reservedMicro >= b.LimitMicro-usedMicro {
			return true
		}
	}
	return false
}
