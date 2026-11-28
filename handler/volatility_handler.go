package handler

import (
	"context"
	"fmt"
	"strings"

	z "github.com/Oudwins/zog"
	"github.com/mehdihadeli/go-mediatr"
)

type VolatilityHandler struct {
	executor QueryExecutor
}

func NewVolatilityHandler(executor QueryExecutor) *VolatilityHandler {
	return &VolatilityHandler{executor: executor}
}

var VolatilityQuerySchema = z.Struct(z.Shape{
	"Symbol":       z.String().Required(),
	"LookbackDays": z.Int().Required(),
	"Mode":         z.String().Required(),
	"Delta":        z.Int().Optional(),
	"Strike":       z.Int().Optional(),
	"OTMPct":       z.Int().Optional(),
	"ExpiryMode":   z.String().Optional(),
	"DTE":          z.Int().Optional(),
	"Expiration":   z.String().Optional(),
})

func (r *VolatilityQuery) Validate() error {
	if errs := VolatilityQuerySchema.Validate(r); errs != nil {
		return fmt.Errorf("validation failed: %s", z.Issues.Prettify(errs))
	}

	switch strings.ToLower(r.Mode) {
	case "atm":
	case "delta":
		if r.Delta == 0 {
			return fmt.Errorf("validation failed: delta is required for delta mode")
		}
	case "strike":
		if r.Strike == 0 {
			return fmt.Errorf("validation failed: strike is required for strike mode")
		}
	case "otm":
		if r.OTMPct <= 0 {
			return fmt.Errorf("validation failed: otm must be greater than 0")
		}
	default:
		return fmt.Errorf("validation failed: invalid mode %q (want atm, delta, strike, otm)", r.Mode)
	}

	switch strings.ToLower(r.ExpiryMode) {
	case "", "rolling":
	case "fixed":
		if r.Expiration == "" {
			return fmt.Errorf("validation failed: expiration is required for fixed expiry mode")
		}
	default:
		return fmt.Errorf("validation failed: invalid expiry-mode %q (want rolling, fixed)", r.ExpiryMode)
	}

	return nil
}

func init() {
	RegisterStruct[VolatilityQuery, *QueryResponse]("volatility-query", func(d Deps) mediatr.RequestHandler[*VolatilityQuery, *QueryResponse] {
		return NewVolatilityHandler(d.Executor)
	})
}

func (h *VolatilityHandler) Handle(ctx context.Context, req *VolatilityQuery) (*QueryResponse, error) {
	sql := h.buildSQL(req)

	columns, rows, err := h.executor(ctx, req.Symbol, sql, 99999)
	if err != nil {
		return nil, err
	}

	return &QueryResponse{Columns: columns, Rows: rows}, nil
}

func (h *VolatilityHandler) buildSQL(req *VolatilityQuery) string {
	delta := float64(req.Delta) / 100
	mode := strings.ToLower(req.Mode)
	expiryMode := strings.ToLower(req.ExpiryMode)

	var whereClause strings.Builder
	fmt.Fprintf(&whereClause, "WHERE quote_date >= (current_date - %d)", req.LookbackDays)

	qualifyClause := ""
	useQualifyClause := false
	partitionOrderColumn := ""

	switch expiryMode {
	case "rolling":
		useQualifyClause = true
		fmt.Fprintf(&whereClause, " AND dte >= %d", req.DTE)
	case "fixed":
		fmt.Fprintf(&whereClause, " AND expiration_date = '%s'", req.Expiration)
	}

	switch mode {
	case "strike":
		fmt.Fprintf(&whereClause, " AND strike_price = %d", req.Strike)
	case "otm":
		useQualifyClause = true
		partitionOrderColumn = ", otm_diff"
	default: // atm, delta
		useQualifyClause = true
		if mode == "atm" {
			partitionOrderColumn = ", price_strike_diff"
		} else {
			partitionOrderColumn = ", delta_diff"
		}
	}

	if useQualifyClause {
		qualifyClause = fmt.Sprintf(`
        QUALIFY ROW_NUMBER() OVER (
                PARTITION BY quote_date, option_type
                ORDER BY dte ASC %s
        ) = 1`, partitionOrderColumn)
	}

	return fmt.Sprintf(`
	WITH pivoted AS (
		PIVOT (
			SELECT quote_date AS dt, option_type,
				underlying_close_price AS close,
				expiration_date AS expiry,
				strike_price,
				--round((bid_price + ask_price) / 2, 2) AS mid_price,
				COALESCE(
					NULLIF(round((bid_price + ask_price) / 2, 2), 0),
					round(theoretical_price, 2)
				) AS mid_price,
				implied_volatility AS iv,
				underlying_iv30 AS iv30,
				underlying_iv30_percentile AS iv_percentile
			FROM (
				SELECT *,
					abs(strike_price - underlying_close_price) AS price_strike_diff,
					abs(abs(delta) - %g) AS delta_diff,
					abs(
						CASE WHEN option_type = 'C'
							THEN (strike_price - underlying_close_price) / underlying_close_price * 100
							ELSE (underlying_close_price - strike_price) / underlying_close_price * 100
						END - %d
					) AS otm_diff
				FROM base
			) enriched
			%s
			%s
			ORDER BY dt
		)
		ON option_type IN ('C', 'P')
		USING FIRST(strike_price) AS strike,
			FIRST(mid_price) AS mid,
			FIRST(iv) AS iv
		GROUP BY dt, close, iv30, iv_percentile, expiry
	)
	SELECT dt, close, iv30,
		CAST(iv_percentile AS VARCHAR) AS iv_percentile,
		C_iv AS cv,
		P_iv AS pv,
		CAST(C_strike AS BIGINT) AS cs,
		CAST(P_strike AS BIGINT) AS ps,
		C_mid AS cp,
		P_mid AS pp,
		expiry
	FROM pivoted
	ORDER BY dt
	`, delta, req.OTMPct, whereClause.String(), qualifyClause)
}
