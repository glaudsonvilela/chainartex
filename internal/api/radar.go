package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"chainartex/internal/evm"
)

type RadarAutoPilotStatus struct {
	Enabled         bool                 `json:"enabled"`
	IntervalMinutes int                  `json:"interval_minutes"`
	Filter          evm.RadarFilter      `json:"filter"`
	LastScanAt      string               `json:"last_scan_at,omitempty"`
	LastAuditedID   string               `json:"last_audited_id,omitempty"`
	LastTarget      string               `json:"last_target,omitempty"`
	AuditedTargets  []string             `json:"audited_targets"`
	LastScanResult  *evm.RadarScanResult `json:"last_scan_result,omitempty"`
}

type radarAutoPilotManager struct {
	mu              sync.Mutex
	enabled         bool
	intervalMinutes int
	filter          evm.RadarFilter
	lastScanAt      string
	lastAuditedID   string
	lastTarget      string
	auditedSet      map[string]bool
	auditedList     []string
	lastResult      *evm.RadarScanResult
	cancel          context.CancelFunc
}

var globalRadarManager = &radarAutoPilotManager{
	intervalMinutes: 5,
	filter: evm.RadarFilter{
		Chains:          []string{"base", "arbitrum", "bsc", "ethereum", "optimism", "polygon"},
		MinLiquidityUSD: 1000,
		MaxAgeHours:     48,
		OnlyHighRisk:    false,
		Limit:           25,
	},
	auditedSet: make(map[string]bool),
}

func (s *Server) handleRadarScan(w http.ResponseWriter, r *http.Request) {
	var filter evm.RadarFilter
	if r.Method == http.MethodPost && r.Body != nil {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&filter); err != nil {
			writeErr(w, http.StatusBadRequest, "Filtro inválido")
			return
		}
	} else {
		filter.LiquidityMode = r.URL.Query().Get("liquidity_mode")
		if minimum := r.URL.Query().Get("min_reserve_usdc"); minimum != "" {
			if _, err := fmt.Sscan(minimum, &filter.MinReserveUSDC); err != nil {
				writeErr(w, http.StatusBadRequest, "Reserva mínima inválida")
				return
			}
		}
		if ch := strings.TrimSpace(r.URL.Query().Get("chains")); ch != "" {
			filter.Chains = strings.Split(ch, ",")
		}
		if minLiq := strings.TrimSpace(r.URL.Query().Get("min_liquidity_usd")); minLiq != "" {
			fmt.Sscanf(minLiq, "%f", &filter.MinLiquidityUSD)
		}
		if maxAge := strings.TrimSpace(r.URL.Query().Get("max_age_hours")); maxAge != "" {
			fmt.Sscanf(maxAge, "%f", &filter.MaxAgeHours)
		}
		if r.URL.Query().Get("only_high_risk") == "true" {
			filter.OnlyHighRisk = true
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()

	res, err := evm.ScanLiveEVMRadar(ctx, filter)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "Falha ao escanear redes EVM: "+err.Error())
		return
	}

	globalRadarManager.mu.Lock()
	globalRadarManager.lastScanAt = res.ScannedAt
	resCopy := res
	globalRadarManager.lastResult = &resCopy
	globalRadarManager.mu.Unlock()

	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleRadarAudit(w http.ResponseWriter, r *http.Request) {
	writeErr(w, http.StatusGone, "O radar é monitoramento de mercado independente e não inicia auditorias.")
}

func (s *Server) handleRadarAutoPilot(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		writeJSON(w, http.StatusOK, s.getRadarAutoPilotStatus())
		return
	}
	var req struct {
		Enabled         bool            `json:"enabled"`
		IntervalMinutes int             `json:"interval_minutes"`
		Filter          evm.RadarFilter `json:"filter"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "Payload JSON inválido")
		return
	}
	if req.IntervalMinutes <= 0 {
		req.IntervalMinutes = 5
	}
	if req.Filter.MinLiquidityUSD <= 0 {
		req.Filter.MinLiquidityUSD = 1000
	}
	if len(req.Filter.Chains) == 0 {
		req.Filter.Chains = []string{"base", "arbitrum", "bsc", "ethereum", "optimism", "polygon"}
	}

	globalRadarManager.mu.Lock()
	if globalRadarManager.cancel != nil {
		globalRadarManager.cancel()
		globalRadarManager.cancel = nil
	}
	globalRadarManager.enabled = req.Enabled
	globalRadarManager.intervalMinutes = req.IntervalMinutes
	globalRadarManager.filter = req.Filter

	if req.Enabled {
		ctx, cancel := context.WithCancel(context.Background())
		globalRadarManager.cancel = cancel
		go s.runRadarAutoPilotLoop(ctx, req.IntervalMinutes, req.Filter)
	}
	globalRadarManager.mu.Unlock()

	writeJSON(w, http.StatusOK, s.getRadarAutoPilotStatus())
}

func (s *Server) getRadarAutoPilotStatus() RadarAutoPilotStatus {
	globalRadarManager.mu.Lock()
	defer globalRadarManager.mu.Unlock()
	audited := append([]string(nil), globalRadarManager.auditedList...)
	if audited == nil {
		audited = []string{}
	}
	return RadarAutoPilotStatus{
		Enabled:         globalRadarManager.enabled,
		IntervalMinutes: globalRadarManager.intervalMinutes,
		Filter:          globalRadarManager.filter,
		LastScanAt:      globalRadarManager.lastScanAt,
		LastAuditedID:   globalRadarManager.lastAuditedID,
		LastTarget:      globalRadarManager.lastTarget,
		AuditedTargets:  audited,
		LastScanResult:  globalRadarManager.lastResult,
	}
}

func (s *Server) runRadarAutoPilotLoop(ctx context.Context, intervalMin int, filter evm.RadarFilter) {
	ticker := time.NewTicker(time.Duration(intervalMin) * time.Minute)
	defer ticker.Stop()

	// Refresh market observations only; never launch a mission.
	s.runRadarAutoPilotTick(ctx, filter)

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.runRadarAutoPilotTick(ctx, filter)
		}
	}
}

func (s *Server) runRadarAutoPilotTick(ctx context.Context, filter evm.RadarFilter) {
	scanCtx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()

	res, err := evm.ScanLiveEVMRadar(scanCtx, filter)
	if err != nil {
		return
	}

	globalRadarManager.mu.Lock()
	globalRadarManager.lastScanAt = res.ScannedAt
	resCopy := res
	globalRadarManager.lastResult = &resCopy
	globalRadarManager.mu.Unlock()

}
