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
	"github.com/LukaCek/TeraBeckup/internal/copyaudit"
	"github.com/LukaCek/TeraBeckup/internal/engine"
	"github.com/LukaCek/TeraBeckup/internal/enrollment"
	"github.com/LukaCek/TeraBeckup/internal/repository"
	"github.com/LukaCek/TeraBeckup/internal/store"
 "github.com/LukaCek/TeraBeckup/internal/setup"
	"github.com/LukaCek/TeraBeckup/internal/truenas"
)

func run(ctx context.Context,args []string)error{
	flags:=flag.NewFlagSet("terabeckup",flag.ContinueOnError)
	dir:=flags.String("state-dir","./engine-state","private local state directory")
	cfg:=flags.String("config","","private engine configuration JSON")
	enableEnrollment:=flags.Bool("enable-enrollment",false,"allow staging a new TeraBox login without changing configured repositories")
	localAccount:=flags.Bool("local-account",false,"enable one local browser account")
 setupPlan:=flags.String("setup-plan","","private initial setup plan JSON")
 nasConfig:=flags.String("nas-config","","private TrueNAS connection JSON for read-only discovery")
	repoID:=flags.String("repository","","repository ID for offline snapshot reconciliation")
	listen:=flags.String("listen","127.0.0.1:8080","local HTTP address")
	allowNonLoopback:=flags.Bool("allow-non-loopback",false,"allow HTTP inside isolated Docker network; never expose publicly")
	restic:=flags.String("restic","/usr/bin/restic","trusted Restic executable")
	rclone:=flags.String("rclone","/usr/local/bin/rclone","trusted rclone executable")
	accountRepo:=flags.String("account-repo","","account-v1 repository locator for independent recovery")
 recoveryRclone:=flags.String("rclone-config","","private rclone configuration for the original TeraBox account")
 recoveryRoot:=flags.String("restore-root","","existing safe directory for independent restores")
 recoverySnapshot:=flags.String("snapshot","","full snapshot ID to restore; omit to list snapshots")
 recoveryFolder:=flags.String("restore-folder","","new folder name below -restore-root")
 jobID:=flags.Int64("job-id",0,"abandoned job ID for offline recovery")
	compareSource:=flags.String("compare-source","","absolute path to an independent staged source")
	compareRestore:=flags.String("compare-restored","","absolute path to the restored source tree")
	confirmed:=flags.Bool("confirm-exclusive",false,"operator verified old/external processes are stopped")
	if err:=flags.Parse(args);err!=nil{return err}
	if flags.NArg()!=1{return errors.New("usage: terabeckup [flags] init-state|jobs|serve|setup|account-restore|compare-restored-copy|recover-offline|truenas-discover|truenas-pending|truenas-reconcile")}
	cmd:=flags.Arg(0)
	if cmd=="compare-restored-copy"{
		report,err:=copyaudit.Compare(ctx,*compareSource,*compareRestore)
		if err!=nil{return err}
		if err:=json.NewEncoder(os.Stdout).Encode(report);err!=nil{return err}
		if !report.Match{return errors.New("restored copy differs from staged source")}
		return nil
	}
 if cmd=="account-restore"{
  return recoverAccount(ctx,*accountRepo,*recoveryRclone,*recoveryRoot,*recoverySnapshot,*recoveryFolder,*restic,*rclone,os.Stdin,os.Stdout)
 }
	if cmd=="truenas-discover"{
		if *nasConfig==""{return errors.New("truenas-discover requires -nas-config")}
		c,err:=config.LoadNASConnection(*nasConfig);if err!=nil{return err}
		client,err:=truenas.NewClient(c);if err!=nil{return err}
		report,err:=truenas.NewInventory(client,nil,nil).Inspect(ctx);if err!=nil{return err}
		return json.NewEncoder(os.Stdout).Encode(report)
	}
 if cmd=="setup"{
  if *setupPlan==""||*cfg!=""{return errors.New("setup requires -setup-plan, not -config")}
  if err:=validateListen(*listen,*allowNonLoopback);err!=nil{return err}
  var plan config.SetupPlan
  var token string
  var err error
  if *localAccount{plan,token,err=config.LoadLocalSetupPlan(*setupPlan,*dir)}else{plan,token,err=config.LoadSetupPlan(*setupPlan)}
  if err!=nil{return err}
  wizard,err:=setup.New(*dir,*restic,*rclone,plan);if err!=nil{return err}
  ctx,stop:=context.WithCancel(ctx);defer stop()
  m,err:=enrollment.New(*dir,"/usr/local/bin/terabox-web-login");if err!=nil{return err}
  var setupOpts api.SetupOptions
  if *localAccount{setupOpts=api.SetupOptions{AccountRecovery:true,OnSaved:stop}}
  h,err:=api.NewSetup(ctx,wizard,m,token,setupOpts);if err!=nil{return err}
  if *localAccount{h,err=api.WithLocalAccount(*dir,token,"setup",h,wizard.BindAccount);if err!=nil{return err}}
  return serveSetup(ctx,*listen,h)
 }
	if cmd!="init-state"&&cmd!="jobs"&&cmd!="serve"&&cmd!="recover-offline"&&cmd!="truenas-pending"&&cmd!="truenas-reconcile"{return errors.New("unknown command")}
	s,err:=store.Open(*dir);if err!=nil{return err};defer s.Close()
	switch cmd{
	case "init-state":fmt.Println("state initialized");return nil
	case "jobs":
		jobs,err:=s.List(ctx,100);if err!=nil{return err};return json.NewEncoder(os.Stdout).Encode(jobs)
	case "recover-offline":
		return engine.RecoverOffline(ctx,s,*jobID,*confirmed)
	case "truenas-pending","truenas-reconcile":
		if *cfg==""{return errors.New("TrueNAS offline commands require -config")}
		c,_,err:=config.Load(*cfg,*dir);if err!=nil{return err}
		if c.TrueNAS==nil{return errors.New("TrueNAS mode is not configured")}
		journal,err:=truenas.OpenJournal(*dir);if err!=nil{return err}
		if cmd=="truenas-pending"{
			pending,err:=truenas.NewInventory(nil,c.TrueNAS.Selections,journal).Pending();if err!=nil{return err}
			return json.NewEncoder(os.Stdout).Encode(pending)
		}
		if !*confirmed||*repoID==""{return errors.New("truenas-reconcile requires repository and explicit exclusive-access confirmation")}
		owner,err:=s.AcquireOwner();if err!=nil{return err};defer owner.Close()
		if _,active,err:=s.Active(ctx);err!=nil{return err}else if active{return engine.ErrUnresolvedJob}
		bindings:=make([]store.Binding,0,len(c.Repositories))
		for _,r:=range c.Repositories{bindings=append(bindings,c.TrueNAS.Bind(repository.BindingForConfig(r)))}
		if err:=s.BindRepositories(ctx,bindings);err!=nil{return err}
		client,err:=truenas.NewClient(c.TrueNAS.Connection);if err!=nil{return err}
		version,err:=client.Version(ctx);if err!=nil{return err}
		if !truenas.SupportedVersion(version){return errors.New("unsupported TrueNAS version for reconciliation")}
		return truenas.NewInventory(client,c.TrueNAS.Selections,journal).ReconcileAbsent(ctx,*repoID,true)
	case "serve":
		if *cfg==""{return errors.New("serve requires -config")}
		if err:=validateListen(*listen,*allowNonLoopback);err!=nil{return err}
		c,token,err:=config.Load(*cfg,*dir);if err!=nil{return err}
		var nasClient *truenas.Client
		var journal *truenas.Journal
		var inventory *truenas.Inventory
		if c.TrueNAS!=nil{
			nasClient,err=truenas.NewClient(c.TrueNAS.Connection);if err!=nil{return err}
			version,err:=nasClient.Version(ctx);if err!=nil{return err}
			if !truenas.SupportedVersion(version){return errors.New("unsupported TrueNAS version; initial target is 25.10.x")}
			journal,err=truenas.OpenJournal(*dir);if err!=nil{return err}
			inventory=truenas.NewInventory(nasClient,c.TrueNAS.Selections,journal)
			inventory.EnableEmergency(*c.TrueNAS)
		}
		managers:=make(map[string]*repository.Manager,len(c.Repositories))
		runners:=make(map[string]engine.Runner,len(c.Repositories))
		bindings:=make([]store.Binding,0,len(c.Repositories))
		for _,r:=range c.Repositories{
			newManager:=repository.New
			if c.TrueNAS!=nil&&c.TrueNAS.EmergencyMode{newManager=repository.NewForEmergency}
			m,err:=newManager(r,*restic,*rclone);if err!=nil{return fmt.Errorf("repository configuration invalid: %w",err)}
			managers[r.ID]=m
			binding:=m.Binding()
			if c.TrueNAS==nil{runners[r.ID]=m}else{
				selection:=c.TrueNAS.Selections[r.ID]
				if err:=m.EnableSnapshotOnly(selection.Source);err!=nil{return err}
				runner,err:=truenas.NewRunner(nasClient,m,journal,r.ID,selection);if err!=nil{return err}
				if c.TrueNAS.EmergencyMode {
                    selections:=c.TrueNAS.EmergencyFor(r.ID)
                    roots:=make([]string,0,len(selections))
                    for _,sel:=range selections{roots=append(roots,sel.Source)}
                    if err:=m.EnableEmergencySources(roots);err!=nil{return err}
                    if err:=runner.EnableEmergency(nasClient,m,selections);err!=nil{return err}
                }
                runners[r.ID]=runner
                binding=c.TrueNAS.Bind(binding)
			}
			bindings=append(bindings,binding)
		}
		if err:=s.BindRepositories(ctx,bindings);err!=nil{return err}
		handler,err:=api.New(s,managers,token,inventory);if err!=nil{return err}
		if *enableEnrollment{
			m,err:=enrollment.New(*dir,"/usr/local/bin/terabox-web-login");if err!=nil{return err}
			handler=api.WithEnrollment(ctx,handler,m,token)
		}
  if *localAccount{
   handler,err=api.WithLocalAccount(*dir,token,"dashboard",handler)
   if err!=nil{return err}
  }
		worker:=engine.New(s,runners)
		if c.TrueNAS!=nil&&c.TrueNAS.EmergencyMode{worker.EmergencyOnly()}
		return serve(ctx,*listen,worker,handler)
	}
	return errors.New("unknown command")
}

func validateListen(addr string,allowNonLoopback bool)error{
 host,_,err:=net.SplitHostPort(addr)
 if err!=nil{return err}
 ip:=net.ParseIP(host)
 if !allowNonLoopback&&(ip==nil||!ip.IsLoopback()){return errors.New("only literal loopback address allowed by default")}
 return nil
}

func serveSetup(ctx context.Context,addr string,h http.Handler)error{
 ln,err:=net.Listen("tcp",addr);if err!=nil{return err};defer ln.Close()
 server:=&http.Server{Handler:h,ReadHeaderTimeout:5*time.Second,ReadTimeout:15*time.Second,WriteTimeout:30*time.Second,IdleTimeout:60*time.Second,MaxHeaderBytes:16*1024}
 stopped:=make(chan struct{})
 stop:=context.AfterFunc(ctx,func(){
  defer close(stopped)
  deadline,cancel:=context.WithTimeout(context.Background(),5*time.Second);defer cancel()
  if server.Shutdown(deadline)!=nil{_ = server.Close()}
 })
 defer func(){if !stop(){<-stopped}}()
 fmt.Println("local setup wizard ready")
 err=server.Serve(ln)
 if errors.Is(err,http.ErrServerClosed){return nil}
 return err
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
