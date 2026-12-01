package storage

import (
	"context"
	"path/filepath"
	"testing"

	"chainartex/internal/graph"
)

func TestQuestEventsAttemptCoverage(t *testing.T) {
	s,err:=Open(filepath.Join(t.TempDir(),"coverage.db"))
	if err!=nil { t.Fatal(err) }
	defer s.Close()
	for _,id:=range []string{"a","b"} {
		if err=s.CreateAudit(graph.AuditSession{ID:id,Name:id});err!=nil { t.Fatal(err) }
	}
	id,err:=s.EnqueueQuest(graph.Quest{AuditID:"a",TargetDir:"/fixture",Focus:"first"})
	if err!=nil { t.Fatal(err) }
	if _,err=s.EnqueueQuest(graph.Quest{AuditID:"b",TargetDir:"/fixture",Focus:"foreign"});err!=nil { t.Fatal(err) }
	if _,err=s.ClaimQuest("b","foreign");err!=nil { t.Fatal(err) }
	check:=func(want graph.QuestAttemptCoverage) {
		t.Helper()
		snap,e:=s.CampaignSnapshot(context.Background(),"a",1)
		if e!=nil || snap.AttemptCoverage!=want { t.Fatalf("coverage: got %+v want %+v err=%v",snap.AttemptCoverage,want,e) }
	}
	check(graph.QuestAttemptCoverage{})
	if _,err=s.ClaimQuest("a","first");err!=nil { t.Fatal(err) }
	check(graph.QuestAttemptCoverage{Claims:1,Active:1})
	if err=s.RecoverQuests("a");err!=nil { t.Fatal(err) }
	check(graph.QuestAttemptCoverage{Claims:1,Unobserved:1})
	if _,err=s.ClaimQuest("a","second");err!=nil { t.Fatal(err) }
	o:=graph.QuestAttemptObservation{Attempt:2,Steps:1,DurationMS:1,TerminalReason:"done"}
	if err=s.FinishQuest(id,"second","retryable","done",o);err!=nil { t.Fatal(err) }
	check(graph.QuestAttemptCoverage{Claims:2,Observed:1,Unobserved:1})
	if err=s.ResolveQuest("a",id,"retry","operator requested retry");err!=nil { t.Fatal(err) }
	if _,err=s.ClaimQuest("a","third");err!=nil { t.Fatal(err) }
	check(graph.QuestAttemptCoverage{Claims:3,Observed:1,Active:1,Unobserved:1})
	// Simulate an inconsistent historical counter. The projection must
	// report the discrepancy, not silently rewrite the underlying row.
	if _,err=s.db.Exec(`UPDATE campaign_quests SET attempts=1 WHERE id=?`,id);err!=nil { t.Fatal(err) }
	check(graph.QuestAttemptCoverage{Claims:1,Active:1,InconsistentTasks:1,RecordsOutsideCounter:1})
	var attempts int
	if err=s.db.QueryRow(`SELECT attempts FROM campaign_quests WHERE id=?`,id).Scan(&attempts);err!=nil || attempts!=1 { t.Fatalf("read model mutated state: %d %v",attempts,err) }
	other,err:=s.CampaignSnapshot(context.Background(),"b",1)
	if err!=nil || other.AttemptCoverage!=(graph.QuestAttemptCoverage{Claims:1,Active:1}) { t.Fatalf("foreign coverage: %+v %v",other.AttemptCoverage,err) }
}
