package main

import (
	"encoding/json"
	"math/rand"
	"reflect"
	"testing"
	"bytes"
)

func TestBookingLabPairedReference(t *testing.T) {
	r,err:=runBookingLab()
	if err!=nil||r.Total!=8||r.RevisedCorrect!=8||r.BaselineCorrect!=4 {
		t.Fatalf("unexpected paired evaluation: %+v %v",r,err)
	}
}
func TestBookingLabInputOrderDoesNotChangeRecommendation(t *testing.T) {
	rng:=rand.New(rand.NewSource(20261201))
	for _,f:=range bookingFixtures() {
		expected,err:=recommendRoom(f.Case)
		if err!=nil {t.Fatal(err)}
		c:=f.Case
		c.Rooms=append([]RoomOption(nil),c.Rooms...)
		c.Notices=append([]RoomNotice(nil),c.Notices...)
		for i:=0;i<40;i++ {
			rng.Shuffle(len(c.Rooms),func(i,j int){c.Rooms[i],c.Rooms[j]=c.Rooms[j],c.Rooms[i]})
			rng.Shuffle(len(c.Notices),func(i,j int){c.Notices[i],c.Notices[j]=c.Notices[j],c.Notices[i]})
			got,err:=recommendRoom(c)
			if err!=nil||!reflect.DeepEqual(expected,got){t.Fatalf("order dependence %s: %+v %v",f.Name,got,err)}
		}
	}
}
func TestBookingLabConflictAndResourceLimits(t *testing.T) {
	c:=BookingCase{People:5,Budget:7,Rooms:[]RoomOption{{"a",6,8},{"b",6,7},{"c",4,4}},
		Notices:[]RoomNotice{{"1","a",1,true,true},{"2","b",1,true,true},{"3","b",1,true,false},{"4","c",1,true,true}}}
	got,err:=recommendRoom(c)
	if err!=nil||got.Room!=""||got.Disposition!="abstain"{t.Fatalf("must abstain: %+v %v",got,err)}
	c.Notices=append(c.Notices,RoomNotice{"5","b",2,true,true})
	got,err=recommendRoom(c)
	if err!=nil||got.Room!="b"||got.Disposition!="recommend"{t.Fatalf("new revision not honored: %+v %v",got,err)}
	if got.States[1].Room!="b"||!reflect.DeepEqual(got.States[1].SourceIDs,[]string{"5"}){t.Fatalf("wrong provenance: %+v",got.States)}
	c.Notices=append(c.Notices,RoomNotice{"5","b",3,true,false})
	if _,err=recommendRoom(c);err==nil{t.Fatal("duplicate record accepted")}
}
func TestBookingLabCLI(t *testing.T){
	var buf bytes.Buffer
	if err:=run([]string{"booking-lab"},&buf);err!=nil{t.Fatal(err)}
	var result BookingLabReport
	if err:=json.Unmarshal(buf.Bytes(),&result);err!=nil||result.Total!=8{t.Fatalf("CLI result %+v %v",result,err)}
}
