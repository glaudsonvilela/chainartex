package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
)

func readSubmission(path string)(Submission,error){
	var s Submission
	f,err:=os.Open(path);if err!=nil{return s,err};defer f.Close()
	const maxBytes=1<<20
	stat,err:=f.Stat();if err!=nil{return s,err}
	if stat.Size()>maxBytes{return s,fmt.Errorf("submission exceeds 1 MiB")}
	dec:=json.NewDecoder(io.LimitReader(f,maxBytes+1));dec.DisallowUnknownFields()
	if err=dec.Decode(&s);err!=nil{return s,err}
	var extra any
	if err=dec.Decode(&extra);!errors.Is(err,io.EOF){return s,fmt.Errorf("expected one JSON submission")}
	return s,nil
}

func run(args []string,w io.Writer)error{
	var result any
	switch {
	case len(args)==1&&args[0]=="booking-lab":
		report,err:=runBookingLab();if err!=nil{return err}
		result=report
	case len(args)==1&&args[0]=="cases":
		result=struct{
			Corpus string `json:"corpus"`
			Cases []Case `json:"cases"`
		}{corpusVersion,publicCases()}
	case len(args)==2&&args[0]=="score":
		s,err:=readSubmission(args[1]);if err!=nil{return err}
		result,err=score(s);if err!=nil{return err}
	case len(args)==3&&args[0]=="compare":
		b,err:=readSubmission(args[1]);if err!=nil{return err}
		a,err:=readSubmission(args[2]);if err!=nil{return err}
		result,err=compare(b,a);if err!=nil{return err}
	default:
		return fmt.Errorf("usage: cognition cases | score ANSWERS.json | compare BEFORE.json AFTER.json | booking-lab")
	}
	enc:=json.NewEncoder(w);enc.SetIndent("","  ");return enc.Encode(result)
}
func main(){
	if err:=run(os.Args[1:],os.Stdout);err!=nil{fmt.Fprintln(os.Stderr,err);os.Exit(1)}
}
