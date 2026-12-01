package main

import (
	"fmt"
	"slices"
	"sort"
)

// StabilityReport describes two completed evaluation conditions, including
// invalid or absent responses omitted by the strict model probe. It does not
// infer what an invalid response meant.
type StabilityReport struct {
	Corpus string `json:"corpus"`
	First Report `json:"first"`
	Second Report `json:"second"`
	BothPresent int `json:"both_present"`
	FirstOnly int `json:"first_only"`
	SecondOnly int `json:"second_only"`
	NeitherPresent int `json:"neither_present"`
	DecisionAgreement int `json:"decision_agreement"`
	EvidenceAgreement int `json:"evidence_agreement"`
	BothPassed int `json:"both_passed"`
	FirstOnlyPassed int `json:"first_only_passed"`
	SecondOnlyPassed int `json:"second_only_passed"`
	Cases []StabilityCase `json:"cases"`
}

type StabilityCase struct {
	ID string `json:"id"`
	Skill string `json:"skill"`
	Availability string `json:"availability"`
	DecisionAgreement *bool `json:"decision_agreement"`
	EvidenceAgreement *bool `json:"evidence_agreement"`
	FirstPassed bool `json:"first_passed"`
	SecondPassed bool `json:"second_passed"`
}

func answerIndex(s Submission) map[string]Answer {
	out:=map[string]Answer{}
	for _,a:=range s.Answers {out[a.ID]=a}
	return out
}

func equalEvidence(a,b []string) bool {
	x:=append([]string(nil),a...)
	y:=append([]string(nil),b...)
	sort.Strings(x)
	sort.Strings(y)
	return slices.Equal(x,y)
}

// measureStability is descriptive, not a paired improvement claim. Missing
// answers remain missing and never count as agreement.
func measureStability(first,second Submission)(StabilityReport,error){
	if first.Label==second.Label {return StabilityReport{},fmt.Errorf("distinct condition labels required")}
	f,err:=score(first);if err!=nil{return StabilityReport{},err}
	s,err:=score(second);if err!=nil{return StabilityReport{},err}
	a,b:=answerIndex(first),answerIndex(second)
	out:=StabilityReport{Corpus:corpusVersion,First:f,Second:s,Cases:[]StabilityCase{}}
	for i,r:=range f.Results{
		other:=s.Results[i]
		x:=StabilityCase{ID:r.ID,Skill:r.Skill,FirstPassed:r.Passed,SecondPassed:other.Passed}
		switch {
		case r.Present&&other.Present:
			out.BothPresent++
			x.Availability="both"
			d:=a[r.ID].Decision==b[r.ID].Decision
			e:=equalEvidence(a[r.ID].Evidence,b[r.ID].Evidence)
			x.DecisionAgreement=&d
			x.EvidenceAgreement=&e
			if d {out.DecisionAgreement++}
			if e {out.EvidenceAgreement++}
		case r.Present:
			out.FirstOnly++
			x.Availability="first_only"
		case other.Present:
			out.SecondOnly++
			x.Availability="second_only"
		default:
			out.NeitherPresent++
			x.Availability="neither"
		}
		switch{
		case r.Passed&&other.Passed:out.BothPassed++
		case r.Passed:out.FirstOnlyPassed++
		case other.Passed:out.SecondOnlyPassed++
		}
		out.Cases=append(out.Cases,x)
	}
	return out,nil
}
