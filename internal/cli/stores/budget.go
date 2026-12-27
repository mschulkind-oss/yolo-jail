package stores

// Budget statuses, as yolo.stores/1 reports them. "over" is the only status that names a store
// as exceeding its advisory limit; "unknown" means the walk cannot prove either side.
const (
	BudgetUnder   = "under"
	BudgetOver    = "over"
	BudgetUnknown = "unknown"
)

// StoreBudget is one store's advisory budget status (SB-D6, SB-D9). It annotates the report and
// never causes a deletion: a budget is a visibility limit, not an eviction ceiling (OQ-SB1).
type StoreBudget struct {
	LimitBytes int64  `json:"limit_bytes"`
	Status     string `json:"status"`
	OverBytes  int64  `json:"over_bytes"`
}

// EvaluateBudget judges one store's bytes against its limit under the honest-sizing rules (SB-D3).
//
// A measured or cached size is exact, so it is over or under. A partial size is a LOWER BOUND:
// it can prove "over" but never "under", so below the limit it reads "unknown". An unknown size
// is never zero, so it is "unknown". An absent store is zero bytes and so is under.
func EvaluateBudget(sizing Sizing, bytes, limitBytes int64) StoreBudget {
	b := StoreBudget{LimitBytes: limitBytes, Status: BudgetUnknown}
	switch sizing {
	case SizingMeasured, SizingCached:
		b.Status = BudgetUnder
		if bytes > limitBytes {
			b.Status = BudgetOver
			b.OverBytes = bytes - limitBytes
		}
	case SizingPartial:
		if bytes > limitBytes {
			b.Status = BudgetOver
			b.OverBytes = bytes - limitBytes
		}
	case SizingAbsent:
		b.Status = BudgetUnder
	}
	return b
}

// budgetFor finds a store's configured limit. An exact Store.Key match wins; Store.Name is the
// convenience fallback (SB-D6), so `pants/lmdb_store` works while the stable key stays canonical.
func budgetFor(s Store, budgets map[string]int64) (int64, bool) {
	if v, ok := budgets[s.Key]; ok {
		return v, true
	}
	if s.Name != "" {
		if v, ok := budgets[s.Name]; ok {
			return v, true
		}
	}
	return 0, false
}

// attachBudgets gives each budgeted store its status and counts the over-budget ones. A budget
// whose key matches no store is dormant and silently ignored, so one config serves every machine.
func attachBudgets(rep *Report, budgets map[string]int64) {
	rep.OverBudgetCount = 0
	for i := range rep.Stores {
		limit, ok := budgetFor(rep.Stores[i], budgets)
		if !ok {
			continue
		}
		b := EvaluateBudget(rep.Stores[i].Sizing, rep.Stores[i].Bytes, limit)
		rep.Stores[i].Budget = &b
		if b.Status == BudgetOver {
			rep.OverBudgetCount++
		}
	}
}
