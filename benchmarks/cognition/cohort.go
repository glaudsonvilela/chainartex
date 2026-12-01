package main

import (
	"fmt"
	"strings"
)

// Cohort is an operator-supplied collection of paired answers to the benign
// public corpus. Metadata identifies claimed conditions, not verified model
// provenance. This package performs no inference or external actions.
type Cohort struct {
	Corpus string `json:"corpus"`
	BeforeCondition string `json:"before_condition"`
	AfterCondition string `json:"after_condition"`
	Pairs []CohortPair `json:"pairs"`
}

type CohortPair struct {
	ID string `json:"id"`
	Before Submission `json:"before"`
	After Submission `json:"after"`
}

type PairedCounts struct {
	Before Counts `json:"before"`
	After Counts `json:"after"`
	Gains int `json:"gains"`
	Losses int `json:"losses"`
}

type PairSummary struct {
	ID string `json:"id"`
	BeforePassed int `json:"before_passed"`
	AfterPassed int `json:"after_passed"`
	Gains []string `json:"gains"`
	Losses []string `json:"losses"`
}

type CohortReport struct {
	Corpus string `json:"corpus"`
	BeforeCondition string `json:"before_condition"`
	AfterCondition string `json:"after_condition"`
	PairCount int `json:"pair_count"`
	ImprovedPairs int `json:"improved_pairs"`
	RegressedPairs int `json:"regressed_pairs"`
	TiedPairs int `json:"tied_pairs"`
	Overall PairedCounts `json:"overall"`
	Skills map[string]PairedCounts `json:"skills"`
	Pairs []PairSummary `json:"pairs"`
	Limitations []string `json:"limitations"`
}

func addCounts(a,b Counts) Counts {
	return Counts{Total:a.Total+b.Total,Answered:a.Answered+b.Answered,
		DecisionCorrect:a.DecisionCorrect+b.DecisionCorrect,
		EvidenceExact:a.EvidenceExact+b.EvidenceExact,Passed:a.Passed+b.Passed}
}

func compareCohort(c Cohort) (CohortReport,error) {
	if c.Corpus!=corpusVersion {return CohortReport{},fmt.Errorf("corpus version mismatch")}
	if strings.TrimSpace(c.BeforeCondition)==""||strings.TrimSpace(c.AfterCondition)==""||strings.TrimSpace(c.BeforeCondition)==strings.TrimSpace(c.AfterCondition) {
		return CohortReport{},fmt.Errorf("distinct nonempty conditions required")
	}
	if len(c.Pairs)<2||len(c.Pairs)>100 {return CohortReport{},fmt.Errorf("expected 2 to 100 complete paired runs")}
	out:=CohortReport{Corpus:c.Corpus,BeforeCondition:c.BeforeCondition,AfterCondition:c.AfterCondition,
		PairCount:len(c.Pairs),Skills:map[string]PairedCounts{},Pairs:[]PairSummary{},
		Limitations:[]string{"Operator-supplied labels do not verify model identity or independence.",
			"Repeated responses to the same public cases do not constitute a hidden holdout.",
			"Descriptive results are not evidence of production autonomy or learning."}}
	seen:=map[string]bool{}
	for _,p:=range c.Pairs {
		id:=strings.TrimSpace(p.ID)
		if id==""||seen[id] {return CohortReport{},fmt.Errorf("empty or duplicate pair ID")}
		seen[id]=true
		if p.Before.Label!=c.BeforeCondition||p.After.Label!=c.AfterCondition {
			return CohortReport{},fmt.Errorf("pair %s: condition label mismatch",id)
		}
		r,err:=compare(p.Before,p.After)
		if err!=nil{return CohortReport{},fmt.Errorf("pair %s: %w",id,err)}
		out.Overall.Before=addCounts(out.Overall.Before,r.Before.Counts)
		out.Overall.After=addCounts(out.Overall.After,r.After.Counts)
		out.Overall.Gains+=len(r.Gained)
		out.Overall.Losses+=len(r.Lost)
		switch {
		case r.DeltaPassed>0:out.ImprovedPairs++
		case r.DeltaPassed<0:out.RegressedPairs++
		default:out.TiedPairs++
		}
		for skill,b:=range r.Before.Skills {
			s:=out.Skills[skill]
			s.Before=addCounts(s.Before,b)
			s.After=addCounts(s.After,r.After.Skills[skill])
			out.Skills[skill]=s
		}
		for i,b:=range r.Before.Results {
			a:=r.After.Results[i]
			s:=out.Skills[b.Skill]
			if !b.Passed&&a.Passed{s.Gains++}
			if b.Passed&&!a.Passed{s.Losses++}
			out.Skills[b.Skill]=s
		}
		out.Pairs=append(out.Pairs,PairSummary{ID:id,BeforePassed:r.Before.Counts.Passed,AfterPassed:r.After.Counts.Passed,Gains:r.Gained,Losses:r.Lost})
	}
	return out,nil
}
