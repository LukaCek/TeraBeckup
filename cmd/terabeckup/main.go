package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/LukaCek/TeraBeckup/internal/api"
	"github.com/LukaCek/TeraBeckup/internal/config"
	"github.com/LukaCek/TeraBeckup/internal/engine"
	"github.com/LukaCek/TeraBeckup/internal/repository"
	"github.com/LukaCek/TeraBeckup/internal/store"
)

func run(ctx context.Context,args []string)error{
	flags:=flag.NewFlagSet("terabeckup",flag.ContinueOnError)
	dir:=flags.String("state-dir","./engine-state","private local state directory")
	cfg:=flags.String("config","","private configuration JSON for serve")
	listen:=flags.String("listen","127.0.0.1:8080","local HTTP address")
	allowNonLoopback:=flags.Bool("allow-non-loopback",false,"allow HTTP inside isolated Docker network; never expose publicly")
	restic:=flags.String("restic","/usr/bin/restic","trusted Restic executable")
	rclone:=flags.String("rclone","/usr/local/bin/rclone","trusted rclone executable")
	jobID:=flags.Int64("job-id",0,"abandoned job ID for offline recovery")
	confirmed:=flags.Bool("confirm-exclusive",false,"operator verified old/external processes are stopped")
	if err:=flags.Parse(args);err!=nil{return err}
	if flags.NArg()!=1{return errors.New("usage: terabeckup [flags] init-state|jobs|serve|recover-offline")}
	cmd:=flags.Arg(0)
	if cmd!="init-state"&&cmd!="jobs"&&cmd!="serve"&&cmd!="recover-offline"{return errors.New("unknown command")}
	s,err:=store.Open(*dir);if err!=nil{return err};defer s.Close()
	switch cmd{
	case "init-state":fmt.Println("state initialized");return nil
	case "jobs":
		jobs,err:=s.List(ctx,100);if err!=nil{return err};return json.NewEncoder(os.Stdout).Encode(jobs)
	case "recover-offline":
		return engine.RecoverOffline(ctx,s,*jobID,*confirmed)
	case "serve":
		if *cfg==""{return errors.New("serve requires -config")}
		host,_,err:=net.SplitHostPort(*listen);if err!=nil{return err}
		ip:=net.ParseIP(host)
		if !*allowNonLoopback&&(ip==nil||!ip.IsLoopback()){return errors.New("only literal loopback address allowed by default")}
		c,token,err:=config.Load(*cfg,*dir);if err!=nil{return err}
		managers:=make(map[string]*repository.Manager,len(c.Repositories))
		runners:=make(map[string]engine.Runner,len(c.Repositories))
		bindings:=make([]store.Binding,0,len(c.Repositories))
		for _,r:=range c.Repositories{
			m,err:=repository.New(r,*restic,*rclone);if err!=nil{return fmt.Errorf("repository configuration invalid: %w",err)}
			managers[r.ID]=m;runners[r.ID]=m;bindings=append(bindings,m.Binding())
		}
		if err:=s.BindRepositories(ctx,bindings);err!=nil{return err}
		handler,err:=api.New(s,managers,token);if err!=nil{return err}
		return serve(ctx,*listen,engine.New(s,runners),handler)
	}
	return errors.New("unknown command")
}

func serve(ctx context.Context,addr string,e *engine.Engine,h http.Handler)error{
	ln,err:=net.Listen("tcp",addr);if err!=nil{return err};defer ln.Close()
	ctx,cancel:=context.WithCancel(ctx);defer cancel()
	ready:=make(chan struct{});worker:=make(chan error,1)
	go func(){worker<-e.ServeReady(ctx,time.Second,ready)}()
	select{case <-ready:case err:=<-worker:return err;case <-ctx.Done():return <-worker}
	server:=&http.Server{Handler:h,ReadHeaderTimeout:5*time.Second,ReadTimeout:15*time.Second,WriteTimeout:30*time.Second,IdleTimeout:60*time.Second,MaxHeaderBytes:16*1024}
	web:=make(chan error,1)
	go func(){err:=server.Serve(ln);if errors.Is(err,http.ErrServerClosed){err=nil};web<-err}()
	fmt.Println("local backup engine ready")
	var result error
	workerEnded,webEnded:=false,false
	select{
	case result=<-worker:workerEnded=true
	case result=<-web:webEnded=true
	case <-ctx.Done():
	}
	cancel()
	stop,done:=context.WithTimeout(context.Background(),5*time.Second)
	if err:=server.Shutdown(stop);err!=nil{server.Close();if result==nil{result=err}}
	done()
	if !webEnded{if err:=<-web;result==nil{result=err}}
	if !workerEnded{if err:=<-worker;result==nil{result=err}}
	return result
}
func main(){
	ctx,stop:=signal.NotifyContext(context.Background(),os.Interrupt,syscall.SIGTERM);defer stop()
	if err:=run(ctx,os.Args[1:]);err!=nil{fmt.Fprintln(os.Stderr,err);os.Exit(1)}
}
