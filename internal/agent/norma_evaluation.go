package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"time"

	"chainartex/internal/graph"
	"chainartex/internal/llm"
	"chainartex/internal/normaruntime"
	"github.com/Autumn-27/norma/harness"
	"github.com/Autumn-27/norma/permission"
	"github.com/Autumn-27/norma/tool"
)

// runNormaEvaluation is the shared SDK loop with an evaluator-owned tool set.
// It cannot fall through to production tools, RPC or public target discovery.
func (e *Engine) runNormaEvaluation(ctx context.Context, sess graph.AuditSession) {
	profile := e.localEvaluation
	guard := newExecutionGuardWithUsage(sess.MaxTurns, sess.MaxTokenBudget, sess.CurrentTurn, sess.TokensUsed)
	e.registerActiveGuard(sess.ID, guard)
	finished := false
	summary := ""
	provider := &llm.NormaProvider{LegacyActions: true, Infer: func(ctx context.Context, messages []llm.Message) (llm.Response, error) {
		if finished {
			return llm.Response{Content: summary}, nil
		}
		if guard.StopRequested() {
			return llm.Response{}, context.Canceled
		}
		turns, tokens := guard.BudgetRemaining()
		if turns <= 0 || tokens <= 0 {
			return llm.Response{}, fmt.Errorf("local evaluation budget exhausted")
		}
		response, err := profile.Infer(ctx, messages)
		used, total, ok := guard.Consume(1, response.TokensUsed)
		sess.CurrentTurn = used
		sess.TokensUsed = total
		if storeErr := e.store.UpdateAudit(sess); storeErr != nil {
			return response, storeErr
		}
		if err != nil {
			return response, err
		}
		if !ok {
			return response, fmt.Errorf("local evaluation budget exhausted")
		}
		return response, nil
	}}
	specs := profile.Tools
	if len(specs) == 0 {
		specs = localEvaluationSpecs()
	}
	registered := make([]tool.CoreTool, 0, len(specs))
	for _, spec := range specs {
		spec := spec
		// Normalize the schema representation consumed by Norma.
		b, _ := json.Marshal(spec.Parameters)
		var schema map[string]any
		_ = json.Unmarshal(b, &schema)
		registered = append(registered, tool.Build(tool.Spec{Name: spec.Name, Description: spec.Description, Schema: schema,
			Concurrent: func(json.RawMessage) bool { return false },
			Permissions: func(context.Context, json.RawMessage, permission.Context) permission.Decision {
				return permission.Allowed()
			},
			Run: func(ctx context.Context, raw json.RawMessage, _ *tool.ToolContext) (tool.Result, error) {
				if finished {
					return tool.Errorf("evaluation already finished; remaining calls not executed"), nil
				}
				if guard.StopRequested() {
					return tool.Result{}, context.Canceled
				}
				var args map[string]any
				if err := json.Unmarshal(raw, &args); err != nil {
					return tool.Result{}, err
				}
				observation, done := profile.Tool(ctx, spec.Name, args)
				if _, err := e.postChat(sess.ID, "tool", "local_evaluator", "tool_card", spec.Name, observation, nil); err != nil {
					return tool.Result{}, err
				}
				if done {
					ok, reason := verifyFinishSnapshot(func() (graph.AuditSnapshot, error) { return e.store.GetAuditSnapshot(sess.ID) }, profile.Root, observation, "", false)
					if !ok {
						return tool.Errorf(reason), nil
					}
					finished = true
					summary = observation
				}
				// Evaluator proof grading is separate; this result reports invocation only.
				return tool.Text(observation), nil
			},
		}))
	}
	maxTurns := sess.MaxTurns - sess.CurrentTurn
	if maxTurns <= 0 {
		sess.Status = graph.AuditPaused
		_ = e.store.UpdateAudit(sess)
		return
	}
	if maxTurns > 49 {
		maxTurns = 49
	}
	out, err := normaruntime.Run(ctx, normaruntime.Options{Provider: provider, Root: profile.Root,
		StateDir: filepath.Join(e.cfg.WorkspaceDir, ".norma-evaluation", sess.ID), Tools: registered, SystemPrompt: profile.Prompt,
		MaxTurns: maxTurns + 1, Timeout: 10 * time.Minute,
	}, sess.Objective)
	sess.Status = graph.AuditPaused
	sess.Summary = "Avaliação local inconclusiva: orçamento, interrupção ou término sem decisão validada."
	if finished && err == nil && out.Reason == harness.ReasonCompleted {
		sess.Status = graph.AuditCompleted
		sess.Summary = summary
	}
	if err != nil {
		sess.Summary += " " + err.Error()
	}
	_ = e.store.UpdateAudit(sess)
}

func localEvaluationSpecs() []llm.ToolSpec {
	object := func(props map[string]any, required ...string) map[string]any {
		return map[string]any{"type": "object", "properties": props, "required": required}
	}
	str := map[string]any{"type": "string"}
	return []llm.ToolSpec{
		{Name: "read_code", Description: "Read the single local Solidity fixture", Parameters: object(map[string]any{"file": str}, "file")},
		{Name: "test_hypothesis_foundry", Description: "Execute the evaluator's constrained local property test", Parameters: object(map[string]any{"solidity_code": str}, "solidity_code")},
		{Name: "finish", Description: "Submit the local decision for independent grading", Parameters: object(map[string]any{"decision": str, "summary": str, "proof_id": str}, "decision", "summary")},
	}
}
