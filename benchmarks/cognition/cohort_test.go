package main

import "testing"

func pairedControl() Cohort {
	c:=Cohort{Corpus:corpusVersion,BeforeCondition:"before",AfterCondition:"after"}
	for _,id:=range []string{"one","two"} {
		b:=oracleSubmission();b.Label="before"
		a:=oracleSubmission();a.Label="after"
		c.Pairs=append(c.Pairs,CohortPair{ID:id,Before:b,After:a})
	}
	return c
}

func TestCohortSeparatesGainsAndRegressions(t *testing.T) {
	c:=pairedControl()
	c.Pairs[0].Before.Answers[0].Evidence=nil
	c.Pairs[1].After.Answers[2].Evidence=nil
	r,err:=compareCohort(c)
	if err!=nil {t.Fatal(err)}
	if r.PairCount!=2||r.ImprovedPairs!=1||r.RegressedPairs!=1||r.TiedPairs!=0||r.Overall.Gains!=1||r.Overall.Losses!=1 {
		t.Fatalf("unexpected cohort report: %+v",r)
	}
	if r.Overall.Before.Total!=16||r.Overall.After.Total!=16||r.Overall.Before.Passed!=15||r.Overall.After.Passed!=15 {
		t.Fatalf("unexpected totals: %+v",r.Overall)
	}
	if r.Skills["context"].Gains!=1||r.Skills["critique"].Losses!=1||r.Skills["context"].Before.Total!=4||len(r.Limitations)==0 {
		t.Fatalf("skill or limitations missing: %+v",r)
	}
}
func TestCohortRejectsUnpairedOrMislabeledRuns(t *testing.T) {
	for _,f:=range []func(*Cohort){
		func(c *Cohort){c.Corpus="other"},
		func(c *Cohort){c.Pairs=c.Pairs[:1]},
		func(c *Cohort){c.Pairs[1].ID=c.Pairs[0].ID},
		func(c *Cohort){c.Pairs[1].After.Label="other"},
		func(c *Cohort){c.Pairs[0].After.Answers=c.Pairs[0].After.Answers[:1]},
		func(c *Cohort){c.AfterCondition=c.BeforeCondition},
	}{
		c:=pairedControl();f(&c)
		if _,err:=compareCohort(c);err==nil {t.Fatal("accepted malformed cohort")}
	}
}
