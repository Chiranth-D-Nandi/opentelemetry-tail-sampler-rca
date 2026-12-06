package rca

import (
	"sort"

	"github.com/tracepulse/tracepulse/internal/model"
)

// SpanAnalysis holds the computed critical-path membership and exclusive self-time
// for a single span within a trace DAG.
type SpanAnalysis struct {
	Span            *model.Span
	OnCriticalPath  bool
	ExclusiveSelfNs int64
	DownstreamNs    int64
	IsLeafError     bool
}

// TraceDAGResult is the output of critical-path & self-time analysis for one trace.
type TraceDAGResult struct {
	RootSpan        *model.Span
	SpanAnalyses    map[[8]byte]*SpanAnalysis
	CriticalPath    []*model.Span
	TotalDurationNs int64
	RetryOps        map[[2]uint32]int // (ServiceID, OperationID) -> count in this trace
}

type dagNode struct {
	span     *model.Span
	effStart int64
	effEnd   int64
	children []*dagNode
}

// AnalyzeTraceDAG reconstructs the parent-child DAG for spans, applies deterministic
// clock-skew clamping, computes exact exclusive self-time via child interval union,
// and extracts the blocking critical path from root completion backward.
func AnalyzeTraceDAG(spans []*model.Span) *TraceDAGResult {
	res := &TraceDAGResult{
		SpanAnalyses: make(map[[8]byte]*SpanAnalysis, len(spans)),
		RetryOps:     make(map[[2]uint32]int, 4),
	}
	if len(spans) == 0 {
		return res
	}

	nodes := make(map[[8]byte]*dagNode, len(spans))
	for _, sp := range spans {
		nodes[sp.SpanID] = &dagNode{
			span:     sp,
			effStart: sp.StartTimeNs,
			effEnd:   sp.EndTimeNs,
		}
		res.SpanAnalyses[sp.SpanID] = &SpanAnalysis{
			Span: sp,
		}
		res.RetryOps[[2]uint32{uint32(sp.ServiceID), uint32(sp.OperationID)}]++
	}

	var roots []*dagNode
	for _, sp := range spans {
		n := nodes[sp.SpanID]
		if sp.IsRoot() {
			roots = append(roots, n)
			continue
		}
		parent, ok := nodes[sp.ParentSpanID]
		if !ok {
			// Orphan span (missing parent): treat as an independent root.
			roots = append(roots, n)
			continue
		}
		parent.children = append(parent.children, n)
	}

	if len(roots) == 0 {
		// Cycle fallback: pick earliest-starting span as root.
		earliest := nodes[spans[0].SpanID]
		for _, sp := range spans[1:] {
			if sp.StartTimeNs < earliest.effStart {
				earliest = nodes[sp.SpanID]
			}
		}
		roots = append(roots, earliest)
	}

	// Pick the primary root: prefer true root (ParentSpanID == 0), then longest duration.
	sort.Slice(roots, func(i, j int) bool {
		ri, rj := roots[i].span.IsRoot(), roots[j].span.IsRoot()
		if ri != rj {
			return ri
		}
		return (roots[i].effEnd - roots[i].effStart) > (roots[j].effEnd - roots[j].effStart)
	})

	primaryRoot := roots[0]
	res.RootSpan = primaryRoot.span
	res.TotalDurationNs = primaryRoot.effEnd - primaryRoot.effStart
	if res.TotalDurationNs < 0 {
		res.TotalDurationNs = 0
	}

	// Clamp clock skew recursively from each root downward.
	visited := make(map[[8]byte]bool, len(spans))
	for _, r := range roots {
		clampSkew(r, r.effStart, r.effEnd, visited)
	}

	// Compute exclusive self-time for every span using interval union of children.
	for _, sp := range spans {
		n := nodes[sp.SpanID]
		sa := res.SpanAnalyses[sp.SpanID]
		dur := n.effEnd - n.effStart
		if dur < 0 {
			dur = 0
		}
		childUnion := unionChildIntervals(n.children, n.effStart, n.effEnd)
		sa.DownstreamNs = childUnion
		sa.ExclusiveSelfNs = dur - childUnion
		if sa.ExclusiveSelfNs < 0 {
			sa.ExclusiveSelfNs = 0
		}

		// Leaf error: this span is in error and none of its direct children are in error.
		if sp.IsError() {
			childErr := false
			for _, c := range n.children {
				if c.span.IsError() {
					childErr = true
					break
				}
			}
			sa.IsLeafError = !childErr
		}
	}

	// Extract critical path walking backward from primaryRoot.effEnd.
	var cp []*model.Span
	markCriticalPath(primaryRoot, res.SpanAnalyses, &cp, make(map[[8]byte]bool, len(spans)))
	// Reverse cp so it's ordered root -> leaf.
	for i, j := 0, len(cp)-1; i < j; i, j = i+1, j-1 {
		cp[i], cp[j] = cp[j], cp[i]
	}
	res.CriticalPath = cp
	return res
}

func clampSkew(n *dagNode, minStart, maxEnd int64, visited map[[8]byte]bool) {
	if visited[n.span.SpanID] {
		return
	}
	visited[n.span.SpanID] = true

	if n.effStart < minStart {
		shift := minStart - n.effStart
		n.effStart = minStart
		n.effEnd += shift
	}
	if n.effEnd > maxEnd {
		n.effEnd = maxEnd
	}
	if n.effStart > n.effEnd {
		n.effStart = n.effEnd
	}
	for _, c := range n.children {
		clampSkew(c, n.effStart, n.effEnd, visited)
	}
}

type interval struct {
	start int64
	end   int64
}

func unionChildIntervals(children []*dagNode, parentStart, parentEnd int64) int64 {
	if len(children) == 0 {
		return 0
	}
	ivs := make([]interval, 0, len(children))
	for _, c := range children {
		s := c.effStart
		e := c.effEnd
		if s < parentStart {
			s = parentStart
		}
		if e > parentEnd {
			e = parentEnd
		}
		if e > s {
			ivs = append(ivs, interval{start: s, end: e})
		}
	}
	if len(ivs) == 0 {
		return 0
	}
	sort.Slice(ivs, func(i, j int) bool {
		if ivs[i].start == ivs[j].start {
			return ivs[i].end < ivs[j].end
		}
		return ivs[i].start < ivs[j].start
	})

	var total int64
	curS, curE := ivs[0].start, ivs[0].end
	for _, iv := range ivs[1:] {
		if iv.start <= curE {
			if iv.end > curE {
				curE = iv.end
			}
		} else {
			total += curE - curS
			curS, curE = iv.start, iv.end
		}
	}
	total += curE - curS
	return total
}

// markCriticalPath walks backward from n.effEnd to n.effStart along the blocking
// causal chain of children. Non-blocking parallel branches finishing earlier are excluded.
func markCriticalPath(n *dagNode, analyses map[[8]byte]*SpanAnalysis, cp *[]*model.Span, seen map[[8]byte]bool) {
	if seen[n.span.SpanID] {
		return
	}
	seen[n.span.SpanID] = true

	if sa, ok := analyses[n.span.SpanID]; ok {
		sa.OnCriticalPath = true
	}

	if len(n.children) == 0 {
		*cp = append(*cp, n.span)
		return
	}

	// Sort children by effEnd descending so we pick the latest-finishing blocking child first.
	sorted := make([]*dagNode, len(n.children))
	copy(sorted, n.children)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].effEnd == sorted[j].effEnd {
			return (sorted[i].effEnd - sorted[i].effStart) > (sorted[j].effEnd - sorted[j].effStart)
		}
		return sorted[i].effEnd > sorted[j].effEnd
	})

	*cp = append(*cp, n.span)

	cursor := n.effEnd
	for _, c := range sorted {
		if c.effEnd <= cursor && c.effEnd > n.effStart {
			// This child blocked completion at cursor; recurse into it, then move cursor.
			markCriticalPath(c, analyses, cp, seen)
			if c.effStart < cursor {
				cursor = c.effStart
			}
		}
	}
}
