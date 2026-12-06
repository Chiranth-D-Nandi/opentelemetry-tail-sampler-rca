package genai

import (
	"testing"

	"github.com/tracepulse/tracepulse/internal/intern"
	"github.com/tracepulse/tracepulse/internal/model"
)

func TestFinalizeSpanAndAnalyzeTrace(t *testing.T) {
	tbl := intern.NewTable()

	// 1. Prefill stall case: TTFT = 850ms out of 1000ms total LLM duration.
	sp := model.AcquireSpan()
	defer model.ReleaseSpan(sp)
	sp.Flags = model.FlagHasGenAI
	sp.ServiceID = tbl.Intern("ai-advisor")
	sp.OperationID = tbl.Intern("gen_ai.chat.completions")
	sp.DurationNs = 1_000_000_000
	sp.GenAI = model.GenAIMetrics{
		SystemID:       tbl.Intern("openai"),
		ModelID:        tbl.Intern("gpt-4o"),
		FinishReasonID: tbl.Intern("stop"),
		InputTokens:    1000,
		OutputTokens:   150,
		TTFTNs:         850_000_000,
	}
	FinalizeSpan(sp, tbl)

	if sp.GenAI.DecodeNs != 150_000_000 {
		t.Fatalf("expected DecodeNs=150ms, got %d", sp.GenAI.DecodeNs)
	}
	if sp.GenAI.EstimatedCostMicro <= 0 {
		t.Fatalf("expected positive EstimatedCostMicro, got %d", sp.GenAI.EstimatedCostMicro)
	}

	sum := AnalyzeTrace([]*model.Span{sp}, tbl)
	if !sum.HasGenAI || !sum.PrefillBottleneck || !sum.Anomalous {
		t.Fatalf("expected PrefillBottleneck & Anomalous, got %+v", sum)
	}
	if sum.BottleneckReason != "LLM_PREFILL_STALL" {
		t.Fatalf("expected LLM_PREFILL_STALL, got %s", sum.BottleneckReason)
	}

	// 2. Agent tool-call retry loop case.
	var toolSpans []*model.Span
	for i := 0; i < 4; i++ {
		ts := model.AcquireSpan()
		ts.ServiceID = tbl.Intern("ai-advisor")
		ts.OperationID = tbl.Intern("gen_ai.tool.search_docs")
		toolSpans = append(toolSpans, ts)
	}
	defer func() {
		for _, s := range toolSpans {
			model.ReleaseSpan(s)
		}
	}()

	healthyLLM := model.AcquireSpan()
	defer model.ReleaseSpan(healthyLLM)
	healthyLLM.Flags = model.FlagHasGenAI
	healthyLLM.ServiceID = tbl.Intern("ai-advisor")
	healthyLLM.OperationID = tbl.Intern("gen_ai.chat.completions")
	healthyLLM.DurationNs = 120_000_000
	healthyLLM.GenAI = model.GenAIMetrics{
		ModelID:      tbl.Intern("gemini-2.5-flash"),
		InputTokens:  200,
		OutputTokens: 50,
		TTFTNs:       40_000_000,
	}
	FinalizeSpan(healthyLLM, tbl)

	toolSum := AnalyzeTrace(append(toolSpans, healthyLLM), tbl)
	if !toolSum.Anomalous || toolSum.ToolRetryLoops != 1 || toolSum.BottleneckReason != "AGENT_TOOL_RETRY_LOOP" {
		t.Fatalf("expected AGENT_TOOL_RETRY_LOOP, got %+v", toolSum)
	}
}
