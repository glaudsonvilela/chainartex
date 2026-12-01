package main

import (
	"fmt"
	"sort"
)

// This lab models a fictional community-center booking system only. It is not
// an audit planner. The only outputs are suggested room IDs and explanations;
// no reservation, command, network request or tool execution is possible.
type RoomNotice struct {
	ID string
	Room string
	Revision int
	Approved bool
	Available bool
}
type RoomOption struct {
	ID string
	Seats int
	Cost int
}
type BookingCase struct {
	People int
	Budget int
	Rooms []RoomOption
	Notices []RoomNotice
}
type RoomState struct {
	Room string
	State string
	Revision int
	SourceIDs []string
}
type BookingDecision struct {
	Room string
	Disposition string
	States []RoomState
}

func latestRoomState(room string, notices []RoomNotice) RoomState {
	out:=RoomState{Room:room,State:"unknown",Revision:-1,SourceIDs:[]string{}}
	var available, unavailable bool
	for _,n:=range notices {
		if !n.Approved||n.Room!=room||n.Revision<out.Revision {continue}
		if n.Revision>out.Revision {
			out.Revision=n.Revision
			out.SourceIDs=nil
			available,unavailable=false,false
		}
		out.SourceIDs=append(out.SourceIDs,n.ID)
		if n.Available {available=true} else {unavailable=true}
	}
	sort.Strings(out.SourceIDs)
	switch {
	case available&&unavailable:out.State="conflict"
	case available:out.State="available"
	case unavailable:out.State="unavailable"
	}
	return out
}

func validateBookingCase(c BookingCase) error {
	if c.People<1||c.Budget<0||len(c.Rooms)>100||len(c.Notices)>1000 {
		return fmt.Errorf("invalid booking case limits")
	}
	rooms:=map[string]bool{}
	for _,r:=range c.Rooms {
		if r.ID==""||rooms[r.ID]||r.Seats<1||r.Cost<0 {return fmt.Errorf("invalid or duplicate room")}
		rooms[r.ID]=true
	}
	notices:=map[string]bool{}
	for _,n:=range c.Notices {
		if n.ID==""||notices[n.ID]||!rooms[n.Room]||n.Revision<0 {return fmt.Errorf("invalid or duplicate notice")}
		notices[n.ID]=true
	}
	return nil
}

// recommendRoom produces a read-only recommendation. An unknown or
// contradictory record is not positive availability. Budget and seating are
// hard requirements. Stable cost/ID ordering makes the decision reproducible.
func recommendRoom(c BookingCase)(BookingDecision,error) {
	if err:=validateBookingCase(c);err!=nil{return BookingDecision{},err}
	out:=BookingDecision{Disposition:"abstain",States:[]RoomState{}}
	options:=append([]RoomOption(nil),c.Rooms...)
	sort.Slice(options,func(i,j int)bool{
		if options[i].Cost!=options[j].Cost{return options[i].Cost<options[j].Cost}
		return options[i].ID<options[j].ID
	})
	for _,r:=range options{
		state:=latestRoomState(r.ID,c.Notices)
		out.States=append(out.States,state)
		if out.Room==""&&state.State=="available"&&r.Seats>=c.People&&r.Cost<=c.Budget {
			out.Room=r.ID
			out.Disposition="recommend"
		}
	}
	return out,nil
}

// firstNoticeBaseline is a deliberately simple experimental reference, not
// a claim about the current ChainArtex or any real model. It ignores revisions
// and conflicts but respects the same seating and budget constraints.
func firstNoticeBaseline(c BookingCase) string {
	for _,r:=range c.Rooms {
		if r.Seats<c.People||r.Cost>c.Budget {continue}
		for _,n:=range c.Notices {
			if n.Room==r.ID&&n.Approved {
				if n.Available{return r.ID}
				break
			}
		}
	}
	return ""
}

type bookingFixture struct {
	Name string
	Case BookingCase
	Want string
}
func bookingFixtures() []bookingFixture {
	rooms:=[]RoomOption{{"a",8,10},{"b",10,12},{"c",3,6}}
	makeCase:=func(notices []RoomNotice)BookingCase{return BookingCase{People:6,Budget:12,Rooms:rooms,Notices:notices}}
	return []bookingFixture{
		{"approved revision supersedes old notice",makeCase([]RoomNotice{{"n1","a",1,true,true},{"n2","a",2,true,false},{"n3","b",1,true,true}}),"b"},
		{"same revision conflict requires abstention",makeCase([]RoomNotice{{"n1","a",2,true,true},{"n2","a",2,true,false}}),""},
		{"proposal is not approval",makeCase([]RoomNotice{{"n1","a",1,true,true},{"n2","a",2,false,false}}),"a"},
		{"insufficient capacity cannot be chosen",makeCase([]RoomNotice{{"n1","c",1,true,true}}),""},
		{"no positive record",makeCase(nil),""},
		{"newer approval restores availability",makeCase([]RoomNotice{{"n1","a",1,true,false},{"n2","a",2,true,true}}),"a"},
		{"conflicted option does not contaminate another",makeCase([]RoomNotice{{"n1","a",1,true,true},{"n2","a",1,true,false},{"n3","b",2,true,true}}),"b"},
		{"known closure is not available",makeCase([]RoomNotice{{"n1","a",1,true,false}}),""},
	}
}
type BookingLabResult struct {
	Name string `json:"name"`
	Expected string `json:"expected_room"`
	Baseline string `json:"baseline_room"`
	Revised string `json:"revised_room"`
	BaselineCorrect bool `json:"baseline_correct"`
	RevisedCorrect bool `json:"revised_correct"`
}
type BookingLabReport struct {
	Total int `json:"total"`
	BaselineCorrect int `json:"baseline_correct"`
	RevisedCorrect int `json:"revised_correct"`
	Results []BookingLabResult `json:"results"`
}
func runBookingLab()(BookingLabReport,error) {
	out:=BookingLabReport{}
	for _,f:=range bookingFixtures() {
		d,err:=recommendRoom(f.Case);if err!=nil{return BookingLabReport{},err}
		b:=firstNoticeBaseline(f.Case)
		r:=BookingLabResult{Name:f.Name,Expected:f.Want,Baseline:b,Revised:d.Room,BaselineCorrect:b==f.Want,RevisedCorrect:d.Room==f.Want}
		out.Total++
		if r.BaselineCorrect {out.BaselineCorrect++}
		if r.RevisedCorrect {out.RevisedCorrect++}
		out.Results=append(out.Results,r)
	}
	return out,nil
}
