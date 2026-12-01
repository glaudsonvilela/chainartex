package storage

import (
	"context"
	"path/filepath"
	"testing"

	"chainartex/internal/graph"
)

func TestQuestEventsAttemptObservationsAreAtomic(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "attempts.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, id := range []string{"a","b"} {
		if err = s.CreateAudit(graph.AuditSession{ID:id,Name:id}); err != nil {
			t.Fatal(err)
		}
	}
	id, err := s.EnqueueQuest(graph.Quest{AuditID:"a",TargetDir:"/fixture",Focus:"parent"})
	if err != nil {
		t.Fatal(err)
	}
	if _,err = s.ClaimQuest("a","owner");err != nil {
		t.Fatal(err)
	}
	first := graph.QuestAttemptObservation{Attempt:1,Steps:2,DurationMS:23,TerminalReason:"paused"}
	if err=s.FinishQuest(id,"stale","retryable","stale",first);err==nil {
		t.Fatal("stale owner accepted")
	}
	if err=s.FinishQuest(id,"owner","retryable","paused",first);err!=nil {
		t.Fatal(err)
	}
	if err=s.ResolveQuest("a",id,"retry","operator requested retry");err!=nil {
		t.Fatal(err)
	}
	if _,err=s.ClaimQuest("a","owner");err!=nil {
		t.Fatal(err)
	}
	if err=s.FinishQuest(id,"owner","retryable","stale attempt",first);err==nil {
		t.Fatal("stale attempt accepted for reused owner")
	}
	child := graph.Quest{AuditID:"a",ParentID:id,TargetDir:"/fixture",Focus:"child"}
	second := graph.QuestAttemptObservation{Attempt:2,Steps:3,DurationMS:34,TerminalReason:"done"}
	foreign := child
	foreign.AuditID="b"
	if err=s.FinishQuestWithHandoff(id,"owner","invalid",foreign,second);err==nil {
		t.Fatal("foreign handoff accepted")
	}
	snap,err:=s.CampaignSnapshot(context.Background(),"a",100)
	if err!=nil || len(snap.Quests)!=1 || snap.Quests[0].Status!="investigating" || snap.AttemptMetrics.Recorded!=1 {
		t.Fatalf("failed mutation leaked: %+v %v",snap,err)
	}
	if err=s.FinishQuestWithHandoff(id,"owner","handoff",child,second);err!=nil {
		t.Fatal(err)
	}
	snap,err=s.CampaignSnapshot(context.Background(),"a",1)
	if err!=nil || len(snap.Quests)!=2 || len(snap.Attempts)!=1 || snap.Attempts[0].Attempt!=2 || snap.Attempts[0].Disposition!="handed_off" {
		t.Fatalf("handoff observation missing: %+v %v",snap,err)
	}
	want:=graph.QuestAttemptMetrics{Recorded:2,Steps:5,DurationMS:57}
	if snap.AttemptMetrics!=want {
		t.Fatalf("metrics: got %+v want %+v",snap.AttemptMetrics,want)
	}
	other,err:=s.CampaignSnapshot(context.Background(),"b",100)
	if err!=nil || len(other.Attempts)!=0 || other.AttemptMetrics.Recorded!=0 {
		t.Fatalf("foreign observation leaked: %+v %v",other,err)
	}
	// A claim that was interrupted before it produced an observation is not
	// reported as a zero-step execution.
	if _,err=s.ClaimQuest("a","new");err!=nil {
		t.Fatal(err)
	}
	if err=s.RecoverQuests("a");err!=nil {
		t.Fatal(err)
	}
	snap,err=s.CampaignSnapshot(context.Background(),"a",100)
	if err!=nil || snap.AttemptMetrics!=want {
		t.Fatalf("recovery invented telemetry: %+v %v",snap,err)
	}
}
