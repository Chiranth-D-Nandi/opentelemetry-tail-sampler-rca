package genai

import (
	"strings"

	"github.com/tracepulse/tracepulse/internal/intern"
	"github.com/tracepulse/tracepulse/internal/model"
)

// Thresholds for GenAI anomaly detection.
const (
	DefaultMaxTokensPerSpan   int64  = 16384
	DefaultToolRetryThreshold uint16 = 3
)

// modelPricing holds micro-USD per 1M input/output tokens.
type modelPricing struct {
	inputMicroPer1M  int64
	outputMicroPer1M int64
}

var pricingTable = map[string]modelPricing{
	"gpt-4o":             {inputMicroPer1M: 2_500_000, outputMicroPer1M: 10_000_000},
	"gpt-4o-mini":        {inputMicroPer1M: 150_000, outputMicroPer1M: 600_000},
	"claude-3-5-sonnet":  {inputMicroPer1M: 3_000_000, outputMicroPer1M: 15_000_000},
	"gemini-2.5-pro":     {inputMicroPer1M: 1_250_000, outputMicroPer1M: 10_000_000},
	"gemini-2.5-flash":   {inputMicroPer1M: 150_000, outputMicroPer1M: 600_000},
	"llama-3.3-70b":      {inputMicroPer1M: 590_000, outputMicroPer1M: 790_000},
}

// FinalizeSpan computes derived GenAI metrics (decode latency, cost, anomaly flags)
// after all OTLP attributes have been populated onto s.
func FinalizeSpan(s *model.Span, tbl *intern.Table) {
	if s.Flags&model.FlagHasGenAI == 0 {
		return
	}
	if s.GenAI.TTFTNs > 0 && s.DurationNs > s.GenAI.TTFTNs {
		s.GenAI.DecodeNs = s.DurationNs - s.GenAI.TTFTNs
	}
	if s.GenAI.InputTokens+s.GenAI.OutputTokens > DefaultMaxTokensPerSpan {
		s.Flags |= model.FlagTokenBudgetExceeded
	}
	if s.GenAI.ToolRetryCount >= DefaultToolRetryThreshold {
		s.Flags |= model.FlagToolRetryLoop
	}
	finishReason := tbl.Resolve(s.GenAI.FinishReasonID)
	if finishReason == "error" || finishReason == "content_filter" {
		s.Flags |= model.FlagGenAIError
	}
	if s.IsError() {
		s.Flags |= model.FlagGenAIError
	}

	modelName := strings.ToLower(tbl.Resolve(s.GenAI.ModelID))
	p := lookupPricing(modelName)
	inCost := (s.GenAI.InputTokens * p.inputMicroPer1M) / 1_000_000
	outCost := (s.GenAI.OutputTokens * p.outputMicroPer1M) / 1_000_000
	s.GenAI.EstimatedCostMicro = inCost + outCost
}

func lookupPricing(modelName string) modelPricing {
	if p, ok := pricingTable[modelName]; ok {
		return p
	}
	for k, p := range pricingTable {
		if strings.Contains(modelName, k) {
			return p
		}
	}
	return modelPricing{inputMicroPer1M: 1_000_000, outputMicroPer1M: 3_000_000}
}

// TraceGenAISummary summarizes GenAI behavior across all spans in a trace.
type TraceGenAISummary struct {
	HasGenAI          bool    `json:"has_gen_ai"`
	TotalInputTokens  int64   `json:"total_input_tokens"`
	TotalOutputTokens int64   `json:"total_output_tokens"`
	TotalTTFTMs       float64 `json:"total_ttft_ms"`
	TotalDecodeMs     float64 `json:"total_decode_ms"`
	AvgMsPerToken     float64 `json:"avg_ms_per_token"`
	TotalCostMicroUSD int64   `json:"total_cost_micro_usd"`
	ToolRetryLoops    int     `json:"tool_retry_loops"`
	PrefillBottleneck bool    `json:"prefill_bottleneck"`
	Anomalous         bool    `json:"anomalous"`
	BottleneckReason  string  `json:"bottleneck_reason,omitempty"`
}

// AnalyzeTrace inspects all spans in a trace for GenAI stalls, token budget
// violations, and agent tool-call retry loops.
func AnalyzeTrace(spans []*model.Span, tbl *intern.Table) TraceGenAISummary {
	var sum TraceGenAISummary
	toolOpCounts := make(map[intern.ID]int, 4)

	var totalLLMDurationNs int64
	var totalTTFTNs int64
	var totalDecodeNs int64

	for _, s := range spans {
		opName := tbl.Resolve(s.OperationID)
		if strings.HasPrefix(opName, "gen_ai.tool.") || strings.Contains(opName, "tool_call") {
			toolOpCounts[s.OperationID]++
		}
		if s.Flags&model.FlagHasGenAI == 0 {
			continue
		}
		sum.HasGenAI = true
		sum.TotalInputTokens += s.GenAI.InputTokens
		sum.TotalOutputTokens += s.GenAI.OutputTokens
		sum.TotalCostMicroUSD += s.GenAI.EstimatedCostMicro
		totalLLMDurationNs += s.DurationNs
		totalTTFTNs += s.GenAI.TTFTNs
		totalDecodeNs += s.GenAI.DecodeNs

		if s.Flags&(model.FlagGenAIError|model.FlagTokenBudgetExceeded|model.FlagToolRetryLoop) != 0 {
			sum.Anomalous = true
		}
	}

	for _, cnt := range toolOpCounts {
		if cnt >= int(DefaultToolRetryThreshold) {
			sum.ToolRetryLoops++
			sum.Anomalous = true
		}
	}

	if !sum.HasGenAI {
		return sum
	}

	sum.TotalTTFTMs = float64(totalTTFTNs) / 1e6
	sum.TotalDecodeMs = float64(totalDecodeNs) / 1e6
	if sum.TotalOutputTokens > 0 && totalDecodeNs > 0 {
		sum.AvgMsPerToken = sum.TotalDecodeMs / float64(sum.TotalOutputTokens)
	}
	if totalLLMDurationNs > 0 && totalTTFTNs > 0 {
		prefillRatio := float64(totalTTFTNs) / float64(totalLLMDurationNs)
		if prefillRatio >= 0.60 && sum.TotalTTFTMs >= 400.0 {
			sum.PrefillBottleneck = true
			sum.Anomalous = true
			sum.BottleneckReason = "LLM_PREFILL_STALL"
		}
	}
	if sum.ToolRetryLoops > 0 && sum.BottleneckReason == "" {
		sum.BottleneckReason = "AGENT_TOOL_RETRY_LOOP"
	}
	return sum
}
