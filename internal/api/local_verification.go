package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"chainartex/internal/agent"
)

// Market metadata never becomes an external audit target. The operator must
// provide an existing authorized local source independently of the radar.
func localVerificationRequest(path string, authorized bool) (agent.StartAuditRequest, error) {
	if !authorized || !filepath.IsAbs(path) {
		return agent.StartAuditRequest{}, fmt.Errorf("informe uma cópia local autorizada usando caminho absoluto")
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return agent.StartAuditRequest{}, fmt.Errorf("cópia local não encontrada no servidor")
	}
	info, err := os.Stat(resolved)
	if err != nil || (!info.IsDir() && (!info.Mode().IsRegular() || !strings.EqualFold(filepath.Ext(resolved), ".sol"))) {
		return agent.StartAuditRequest{}, fmt.Errorf("use uma pasta de projeto Solidity ou arquivo .sol local")
	}
	hunt := false
	return agent.StartAuditRequest{
		Name:       "Verificação de contrato local",
		TargetPath: resolved,
		Objective:  "Analise apenas o projeto Solidity local autorizado. Fundamente achados em evidências locais e testes. Não busque outros contratos, não use RPC público, não execute transações reais e não expanda o escopo.",
		HuntMode:   &hunt, MaxTurns: 14, MaxTokenBudget: 120000,
	}, nil
}

func (s *Server) handleLocalVerification(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Path       string `json:"path"`
		Authorized bool   `json:"authorized"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		writeErr(w, http.StatusBadRequest, "Pedido inválido: informe apenas path e authorized.")
		return
	}
	req, err := localVerificationRequest(input.Path, input.Authorized)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	sess, err := s.engine.StartAudit(req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, sess)
}
