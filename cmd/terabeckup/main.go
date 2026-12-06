// terabeckup currently exposes only local inspection commands. No remote operations are enabled.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"

	"github.com/LukaCek/TeraBeckup/internal/store"
)

func run(args []string) error {
	flags:=flag.NewFlagSet("terabeckup",flag.ContinueOnError)
	dir:=flags.String("state-dir","./engine-state","private local state directory")
	if err:=flags.Parse(args);err!=nil{return err}
	if flags.NArg()!=1{return errors.New("usage: terabeckup [-state-dir PATH] init-state|jobs")}
	command:=flags.Arg(0)
	if command!="init-state"&&command!="jobs"{return errors.New("unknown command")}
	s,err:=store.Open(*dir)
	if err!=nil{return err}
	defer s.Close()
	if command=="init-state"{fmt.Println("state initialized");return nil}
	jobs,err:=s.List(context.Background(),100)
	if err!=nil{return err}
	return json.NewEncoder(os.Stdout).Encode(jobs)
}

func main(){
	if err:=run(os.Args[1:]);err!=nil{fmt.Fprintln(os.Stderr,err);os.Exit(1)}
}
