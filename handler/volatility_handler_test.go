package handler

import (
	"strings"
	"testing"
)

func TestVolatilityBuildSQLOTMMode(t *testing.T) {
	h := &VolatilityHandler{}
	sql := h.buildSQL(&VolatilityQuery{
		Symbol:       "AAPL",
		LookbackDays: 30,
		Mode:         "otm",
		OTMPct:       10,
		ExpiryMode:   "rolling",
	})

	if !strings.Contains(sql, "AS otm_diff") {
		t.Fatalf("expected otm_diff column in SQL, got:\n%s", sql)
	}
	if !strings.Contains(sql, "END - 10") {
		t.Fatalf("expected otm target of 10 in SQL, got:\n%s", sql)
	}
	if !strings.Contains(sql, "ORDER BY dte ASC , otm_diff") {
		t.Fatalf("expected qualify clause ordered by otm_diff, got:\n%s", sql)
	}
	if strings.Contains(sql, "AND strike_price =") {
		t.Fatalf("otm mode should not filter by exact strike, got:\n%s", sql)
	}
}

func TestVolatilityBuildSQLStrikeMode(t *testing.T) {
	h := &VolatilityHandler{}
	sql := h.buildSQL(&VolatilityQuery{
		Symbol:       "AAPL",
		LookbackDays: 30,
		Mode:         "strike",
		Strike:       150,
		ExpiryMode:   "fixed",
		Expiration:   "2026-12-19",
	})

	if !strings.Contains(sql, "AND strike_price = 150") {
		t.Fatalf("expected exact strike filter, got:\n%s", sql)
	}
	if strings.Contains(sql, "QUALIFY") {
		t.Fatalf("strike mode with fixed expiry should not use QUALIFY, got:\n%s", sql)
	}
}

func TestVolatilityValidateOTMMode(t *testing.T) {
	if err := Init("/tmp/test-data"); err != nil {
		// Init may have been called already; ignore duplicate behavior registration
	}

	valid := &VolatilityQuery{Symbol: "AAPL", LookbackDays: 30, Mode: "otm", OTMPct: 10}
	if err := valid.Validate(); err != nil {
		t.Fatalf("unexpected validation error: %v", err)
	}

	missing := &VolatilityQuery{Symbol: "AAPL", LookbackDays: 30, Mode: "otm"}
	if err := missing.Validate(); err == nil {
		t.Fatal("expected validation error for missing otm percent")
	}

	outOfRange := &VolatilityQuery{Symbol: "AAPL", LookbackDays: 30, Mode: "otm", OTMPct: 100}
	if err := outOfRange.Validate(); err == nil {
		t.Fatal("expected validation error for out-of-range otm percent")
	}
}

func TestVolatilityValidateModeRequirements(t *testing.T) {
	if err := Init("/tmp/test-data"); err != nil {
	}

	tests := []struct {
		name string
		q    *VolatilityQuery
	}{
		{"invalid mode", &VolatilityQuery{Symbol: "AAPL", LookbackDays: 30, Mode: "bogus"}},
		{"delta without delta", &VolatilityQuery{Symbol: "AAPL", LookbackDays: 30, Mode: "delta"}},
		{"strike without strike", &VolatilityQuery{Symbol: "AAPL", LookbackDays: 30, Mode: "strike"}},
		{"fixed without expiration", &VolatilityQuery{Symbol: "AAPL", LookbackDays: 30, Mode: "atm", ExpiryMode: "fixed"}},
		{"invalid expiry mode", &VolatilityQuery{Symbol: "AAPL", LookbackDays: 30, Mode: "atm", ExpiryMode: "weekly"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.q.Validate(); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}
