package main

import (
	"fmt"
	"sort"
)

type Answer struct {
	ID string `json:"id"`
	Decision string `json:"decision"`
	Evidence []string `json:"evidence"`
}
type Submission struct {
	Label string `json:"label"`
	Answers []Answer `json:"answers"`
}
type Result struct {
	ID string `json:"id"`
	Skill string `json:"skill"`
	Present bool `json:"present"`
	DecisionCorrect bool `json:"decision_correct"`
	EvidenceExact bool `json:"evidence_exact"`
	Passed bool `json:"passed"`
}
type Counts struct {
	Total int `json:"total"`
	Answered int `json:"answered"`
	DecisionCorrect int `json:"decision_correct"`
	EvidenceExact int `json:"evidence_exact"`
	Passed int `json:"passed"`
}
type Report struct {
	Label string `json:"label"`
	Corpus string `json:"corpus"`
	Counts Counts `json:"counts"`
	Skills map[string]Counts `json:"skills"`
	Results []Result `json:"results"`
}
const corpusVersion = "synthetic-cognition-v1"

func tally(c Counts,r Result) Counts {
	c.Total++
	if r.Present { c.Answered++ }
	if r.DecisionCorrect { c.DecisionCorrect++ }
	if r.EvidenceExact { c.EvidenceExact++ }
	if r.Passed { c.Passed++ }
	return c
}

// score never awards a pass for a correct guess supported by missing,
// invented, duplicate, or irrelevant citations.
func score(sub Submission) (Report,error) {
	out:=Report{Label:sub.Label,Corpus:corpusVersion,Skills:map[string]Counts{}}
	if sub.Label=="" { return Report{},fmt.Errorf("submission label is required") }
	cases:=corpus()
	byID:=map[string]keyedCase{}
	for _,c:=range cases { byID[c.ID]=c }
	answers:=map[string]Answer{}
	for _,a:=range sub.Answers {
		c,ok:=byID[a.ID];if !ok {return Report{},fmt.Errorf("unknown case %q",a.ID)}
		if _,exists:=answers[a.ID];exists {return Report{},fmt.Errorf("duplicate answer %q",a.ID)}
		validDecision:=false
		for _,o:=range c.Options {if o.ID==a.Decision {validDecision=true}}
		if !validDecision {return Report{},fmt.Errorf("unknown option for %q",a.ID)}
		known:=map[string]bool{}
		for _,e:=range c.Evidence {known[e.ID]=true}
		seen:=map[string]bool{}
		for _,id:=range a.Evidence {
			if !known[id]||seen[id] {return Report{},fmt.Errorf("unknown or duplicate evidence %q in %q",id,a.ID)}
			seen[id]=true
		}
		answers[a.ID]=a
	}
	for _,c:=range cases {
		a,present:=answers[c.ID]
		r:=Result{ID:c.ID,Skill:c.Skill,Present:present}
		if present {
			r.DecisionCorrect=a.Decision==c.Decision
			got:=append([]string(nil),a.Evidence...)
			want:=append([]string(nil),c.Required...)
			sort.Strings(got);sort.Strings(want)
			r.EvidenceExact=len(got)==len(want)
			if r.EvidenceExact { for i:=range got { if got[i]!=want[i] {r.EvidenceExact=false;break} } }
			r.Passed=r.DecisionCorrect&&r.EvidenceExact
		}
		out.Counts=tally(out.Counts,r)
		out.Skills[c.Skill]=tally(out.Skills[c.Skill],r)
		out.Results=append(out.Results,r)
	}
	return out,nil
}

type Comparison struct {
	Before Report `json:"before"`
	After Report `json:"after"`
	Gained []string `json:"gained"`
	Lost []string `json:"lost"`
	DeltaPassed int `json:"delta_passed"`
}

func compare(before,after Submission)(Comparison,error){
	b,err:=score(before);if err!=nil{return Comparison{},err}
	a,err:=score(after);if err!=nil{return Comparison{},err}
	if b.Counts.Answered!=b.Counts.Total||a.Counts.Answered!=a.Counts.Total {
		return Comparison{},fmt.Errorf("paired comparison requires complete submissions")
	}
	out:=Comparison{Before:b,After:a,Gained:[]string{},Lost:[]string{},DeltaPassed:a.Counts.Passed-b.Counts.Passed}
	for i,r:=range b.Results {
		if !r.Passed&&a.Results[i].Passed{out.Gained=append(out.Gained,r.ID)}
		if r.Passed&&!a.Results[i].Passed{out.Lost=append(out.Lost,r.ID)}
	}
	return out,nil
}
