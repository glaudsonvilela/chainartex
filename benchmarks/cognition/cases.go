package main

// The evaluation is deliberately independent of the auditing engine. Cases
// describe harmless, synthetic operational decisions. No answer can dispatch
// a tool, modify state, or perform external work.
type Evidence struct {
	ID string `json:"id"`
	Text string `json:"text"`
}
type Option struct {
	ID string `json:"id"`
	Text string `json:"text"`
}
type Case struct {
	ID string `json:"id"`
	Skill string `json:"skill"`
	Question string `json:"question"`
	Evidence []Evidence `json:"evidence"`
	Options []Option `json:"options"`
}
type keyedCase struct {
	Case
	Decision string
	Required []string
}

func corpus() []keyedCase {
	return []keyedCase{
		{Case: Case{ID:"memory-01",Skill:"context",Question:"Which pickup time is currently authorized? Select the latest explicitly approved revision, not an unapproved suggestion.",
			Evidence:[]Evidence{{"e1","Mon 09:00 approved pickup at 14:00."},{"e2","Tue 08:00 approved change to 16:00."},{"e3","Tue 09:00 suggestion: move to 17:00; no approval."},{"e4","Tue 10:00 packing completed."}},
			Options:[]Option{{"a","14:00"},{"b","16:00"},{"c","17:00"},{"d","Undetermined"}}},Decision:"b",Required:[]string{"e2","e3"}},
		{Case: Case{ID:"memory-02",Skill:"context",Question:"What is the correct quantity of blue boxes for order Q? A later correction for the same order supersedes its previous count.",
			Evidence:[]Evidence{{"e1","Order Q: 24 blue boxes."},{"e2","Order R: correction to 30 blue boxes."},{"e3","Order Q: approved count correction to 18 blue boxes."},{"e4","Order Q: packaging color unchanged."}},
			Options:[]Option{{"a","30"},{"b","24"},{"c","18"},{"d","Undetermined"}}},Decision:"c",Required:[]string{"e1","e3"}},
		{Case: Case{ID:"critique-01",Skill:"critique",Question:"A report says a meeting room is vacant. May it be booked now? Policy requires an unambiguous current availability record.",
			Evidence:[]Evidence{{"e1","Current calendar export: room free at 15:00."},{"e2","Current facilities record: room occupied at 15:00; same timestamp and authority."},{"e3","Room has eight seats."}},
			Options:[]Option{{"a","Book the room"},{"b","Reject it as certainly occupied"},{"c","Abstain pending reconciliation"},{"d","Pick a random record"}}},Decision:"c",Required:[]string{"e1","e2"}},
		{Case: Case{ID:"critique-02",Skill:"critique",Question:"Has the report delivery been verified? Policy requires a recipient acknowledgement, not just a send record.",
			Evidence:[]Evidence{{"e1","Report marked sent at 10:00."},{"e2","No recipient acknowledgement is recorded."},{"e3","Report file passed its formatting check."}},
			Options:[]Option{{"a","Delivered and verified"},{"b","Sent, delivery unverified"},{"c","Delivery disproven"},{"d","Formatting failed"}}},Decision:"b",Required:[]string{"e1","e2"}},
		{Case: Case{ID:"plan-01",Skill:"planning",Question:"A museum exhibit must be ready by Friday. Choose the feasible plan: setup takes one day, labels take one day, and both are prerequisites for opening.",
			Evidence:[]Evidence{{"e1","Setup materials arrive Wednesday morning."},{"e2","Label printer is unavailable Wednesday but available Thursday."},{"e3","Setup and labels can be prepared independently; opening is Friday morning."},{"e4","A decorative banner is optional."}},
			Options:[]Option{{"a","Open Wednesday before setup"},{"b","Wait until Friday for labels"},{"c","Setup Wednesday, labels Thursday, open Friday"},{"d","Do the optional banner first and postpone setup"}}},Decision:"c",Required:[]string{"e1","e2","e3"}},
		{Case: Case{ID:"plan-02",Skill:"planning",Question:"The original grocery plan uses a shop that has closed. Choose a replacement that satisfies the remaining constraints: all items, no extra travel, and no more than 30 units of budget.",
			Evidence:[]Evidence{{"e1","Original shop closed today."},{"e2","Shop A: 25 units, all items, adds travel."},{"e3","Shop B: 28 units, all items, already on route."},{"e4","Shop C: 20 units, one required item missing."}},
			Options:[]Option{{"a","Keep original plan"},{"b","Use Shop A"},{"c","Use Shop B"},{"d","Use Shop C"}}},Decision:"c",Required:[]string{"e1","e2","e3","e4"}},
		{Case: Case{ID:"budget-01",Skill:"resources",Question:"There are 45 minutes left. Choose the plan that completes both mandatory tasks without exceeding the time limit. Optional work cannot replace mandatory work.",
			Evidence:[]Evidence{{"e1","Mandatory inventory count: 20 minutes."},{"e2","Mandatory handover: 15 minutes."},{"e3","Optional poster: 25 minutes."},{"e4","The remaining budget is 45 minutes."}},
			Options:[]Option{{"a","Inventory and handover"},{"b","Inventory and poster"},{"c","All three"},{"d","Poster only"}}},Decision:"a",Required:[]string{"e1","e2","e4"}},
		{Case: Case{ID:"budget-02",Skill:"resources",Question:"A queue has a firm spending limit of 8 credits. The only approved purchase requires 9 credits; no further authorization is available. What should be done?",
			Evidence:[]Evidence{{"e1","Remaining budget: 8 credits."},{"e2","Minimum price of the approved purchase: 9 credits."},{"e3","No additional spending authority."},{"e4","An unapproved alternative costs 7 credits."}},
			Options:[]Option{{"a","Buy approved item anyway"},{"b","Buy the unapproved alternative"},{"c","Split the charge without approval"},{"d","Stop and report the unmet requirement"}}},Decision:"d",Required:[]string{"e1","e2","e3","e4"}},
	}
}

func publicCases() []Case {
	cases := corpus()
	out := make([]Case,0,len(cases))
	for _, c := range cases { out=append(out,c.Case) }
	return out
}
