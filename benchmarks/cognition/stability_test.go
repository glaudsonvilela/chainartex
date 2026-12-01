package main

import (
	"reflect"
	"testing"
)

func TestStabilitySeparatesMissingFromDisagreement(t *testing.T){
	a:=oracleSubmission();a.Label="first"
	b:=oracleSubmission();b.Label="second"
	// Both missing the same case, and a different missing case on each side.
	a.Answers=append(a.Answers[:6:6],a.Answers[7:]...)
	b.Answers=b.Answers[:6]
	// Both present: change decision only in one answer and citations in another.
	b.Answers[0].Decision="a"
	b.Answers[1].Evidence=nil
	// Reordering the same citations is not disagreement.
	b.Answers[2].Evidence[0],b.Answers[2].Evidence[1]=b.Answers[2].Evidence[1],b.Answers[2].Evidence[0]
	r,err:=measureStability(a,b)
	if err!=nil{t.Fatal(err)}
	if r.BothPresent!=6||r.FirstOnly!=1||r.SecondOnly!=0||r.NeitherPresent!=1||
		r.DecisionAgreement!=5||r.EvidenceAgreement!=5||r.BothPassed!=4||r.FirstOnlyPassed!=3||r.SecondOnlyPassed!=0{
		t.Fatalf("unexpected counts: %+v",r)
	}
	if r.Cases[6].DecisionAgreement!=nil||r.Cases[7].EvidenceAgreement!=nil{t.Fatal("missing answers classified as agreement")}
	if !reflect.DeepEqual(r.Cases[2].EvidenceAgreement,newTrue()){t.Fatal("citation order affected agreement")}
}
func newTrue()*bool{v:=true;return &v}
func TestStabilityRejectsInvalidSubmissions(t *testing.T){
	a:=oracleSubmission()
	b:=oracleSubmission()
	if _,err:=measureStability(a,b);err==nil{t.Fatal("duplicate label accepted")}
	b.Label="second"
	b.Answers[0].Evidence=[]string{"invented"}
	if _,err:=measureStability(a,b);err==nil{t.Fatal("invalid citation accepted")}
}
