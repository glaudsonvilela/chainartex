package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func oracleSubmission() Submission {
	s:=Submission{Label:"answer-key-control"}
	for _,c:=range corpus(){s.Answers=append(s.Answers,Answer{ID:c.ID,Decision:c.Decision,Evidence:append([]string(nil),c.Required...)})}
	return s
}
func TestCorpusIsWellFormed(t *testing.T){
	ids:=map[string]bool{}
	for _,c:=range corpus(){
		if ids[c.ID]||c.ID==""||len(c.Options)<2||len(c.Required)==0 {t.Fatalf("invalid case: %+v",c)}
		ids[c.ID]=true
		e:=map[string]bool{};for _,x:=range c.Evidence{if e[x.ID]||x.ID==""{t.Fatal("duplicate evidence")};e[x.ID]=true}
		o:=map[string]bool{};for _,x:=range c.Options{if o[x.ID]||x.ID==""{t.Fatal("duplicate option")};o[x.ID]=true}
		if !o[c.Decision]{t.Fatal("missing keyed option")}
		required:=map[string]bool{};for _,id:=range c.Required{if !e[id]||required[id]{t.Fatal("invalid required evidence")};required[id]=true}
	}
}
func TestScoreSeparatesCorrectDecisionFromSupport(t *testing.T){
	s:=oracleSubmission()
	s.Answers[0].Evidence=[]string{"e2"}
	r,err:=score(s);if err!=nil{t.Fatal(err)}
	if r.Counts.Total!=8||r.Counts.Passed!=7||r.Counts.DecisionCorrect!=8||r.Counts.EvidenceExact!=7||r.Skills["context"].Passed!=1{t.Fatalf("wrong counts: %+v",r)}
}
func TestMissingAndInvalidAnswers(t *testing.T){
	s:=oracleSubmission();s.Answers=s.Answers[:1]
	r,err:=score(s);if err!=nil||r.Counts.Answered!=1||r.Counts.Passed!=1||r.Counts.Total!=8{t.Fatalf("missing answers: %+v %v",r,err)}
	s.Answers=append(s.Answers,s.Answers[0]);if _,err=score(s);err==nil{t.Fatal("duplicate answer accepted")}
	s=oracleSubmission();s.Answers[0].Evidence=[]string{"fake"};if _,err=score(s);err==nil{t.Fatal("invented evidence accepted")}
	s=oracleSubmission();s.Answers[0].Evidence=[]string{"e2","e2"};if _,err=score(s);err==nil{t.Fatal("duplicate evidence accepted")}
	s=oracleSubmission();s.Answers[0].Decision="unknown";if _,err=score(s);err==nil{t.Fatal("unknown decision accepted")}
}
func TestPairedComparisonExposesRegressions(t *testing.T){
	b:=oracleSubmission();b.Label="before";b.Answers[0].Evidence=nil
	a:=oracleSubmission();a.Label="after";a.Answers[1].Evidence=nil
	r,err:=compare(b,a);if err!=nil{t.Fatal(err)}
	if r.DeltaPassed!=0||len(r.Gained)!=1||r.Gained[0]!="memory-01"||len(r.Lost)!=1||r.Lost[0]!="memory-02"{t.Fatalf("comparison: %+v",r)}
	a.Answers=a.Answers[:1];if _,err=compare(b,a);err==nil{t.Fatal("incomplete paired comparison accepted")}
}
func TestPublicCasesDoNotExposeAnswerKey(t *testing.T){
	var b bytes.Buffer
	if err:=run([]string{"cases"},&b);err!=nil{t.Fatal(err)}
	if strings.Contains(b.String(),`"decision"`)||strings.Contains(b.String(),`"required"`){t.Fatal("answer key leaked into public output")}
	var out struct{Corpus string `json:"corpus"`;Cases []Case `json:"cases"`}
	if err:=json.Unmarshal(b.Bytes(),&out);err!=nil||out.Corpus!=corpusVersion||len(out.Cases)!=8{t.Fatalf("export: %+v %v",out,err)}
}
