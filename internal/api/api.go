// Package api exposes a small authenticated, local administration API.
package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/LukaCek/TeraBeckup/internal/repository"
	"github.com/LukaCek/TeraBeckup/internal/store"
	"github.com/LukaCek/TeraBeckup/internal/truenas"
)

var tokenPattern=regexp.MustCompile("^[a-zA-Z0-9_-]{32,128}$")

type Server struct{
	state *store.Store
	repos map[string]*repository.Manager
	tokenHash [32]byte
	emergencyOnly bool
}

func New(state *store.Store,repos map[string]*repository.Manager,token string,nas ...*truenas.Inventory)(http.Handler,error){
	if !tokenPattern.MatchString(token){return nil,errors.New("API token must be 32-128 URL-safe characters")}
	s:=&Server{state:state,repos:repos,tokenHash:sha256.Sum256([]byte(token))}
	mux:=http.NewServeMux()
	mux.HandleFunc("GET /v1/health",func(w http.ResponseWriter,r *http.Request){respond(w,200,map[string]string{"status":"ok"})})
	mux.HandleFunc("GET /v1/repositories",s.repositories)
	mux.HandleFunc("GET /v1/repositories/{id}/snapshots",s.snapshots)
	mux.HandleFunc("GET /v1/jobs",s.jobs)
	mux.HandleFunc("POST /v1/jobs",s.submit)
	mux.HandleFunc("GET /v1/jobs/{id}",s.job)
	mux.HandleFunc("POST /v1/jobs/{id}/cancel",s.cancel)
	mux.HandleFunc("GET /v1/schedules",s.schedules)
	mux.HandleFunc("PUT /v1/schedules/{id}",s.putSchedule)
	mux.HandleFunc("GET /v1/blocks",s.blocks)
	mux.HandleFunc("POST /v1/repositories/{id}/recovery-check",s.recover)
	if len(nas)>1{return nil,errors.New("only one TrueNAS inventory is supported")}
	if len(nas)==1&&nas[0]!=nil{
		inventory:=nas[0]
		s.emergencyOnly=inventory.EmergencyEnabled()
		if s.emergencyOnly{s.registerEmergency(mux,inventory)}
		mux.HandleFunc("GET /v1/truenas",func(w http.ResponseWriter,r *http.Request){
			ctx,cancel:=context.WithTimeout(r.Context(),20*time.Second);defer cancel()
			report,err:=inventory.Inspect(ctx);if err!=nil{fail(w,503,"truenas_unavailable");return}
			rows,err:=backupCoverage(ctx,s.state,report,inventory.Selections());if err!=nil{fail(w,503,"coverage_unavailable");return}
			respond(w,200,struct{truenas.Report; Coverage []coverageRow `json:"coverage"`}{report,rows})
		})
		mux.HandleFunc("GET /v1/truenas/pending",func(w http.ResponseWriter,r *http.Request){
			pending,err:=inventory.Pending();if err!=nil{fail(w,500,"snapshot_journal_error");return}
			respond(w,200,pending)
		})
	}
	protected:=http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		w.Header().Set("Cache-Control","no-store")
		w.Header().Set("X-Content-Type-Options","nosniff")
		raw,ok:=strings.CutPrefix(r.Header.Get("Authorization"),"Bearer ")
		hash:=sha256.Sum256([]byte(raw))
		if !ok||len(r.Header.Values("Authorization"))!=1||subtle.ConstantTimeCompare(hash[:],s.tokenHash[:])!=1{
			w.Header().Set("WWW-Authenticate","Bearer")
			fail(w,401,"unauthorized");return
		}
		mux.ServeHTTP(w,r)
	})
	return withWebUI(protected),nil
}

func respond(w http.ResponseWriter,status int,v any){
	w.Header().Set("Content-Type","application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter,status int,code string){respond(w,status,map[string]string{"error":code})}
func decode(w http.ResponseWriter,r *http.Request,v any)bool{
	kind,_,err:=mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err!=nil||kind!="application/json"{fail(w,415,"json_required");return false}
	r.Body=http.MaxBytesReader(w,r.Body,64*1024)
	d:=json.NewDecoder(r.Body);d.DisallowUnknownFields()
	if err:=d.Decode(v);err!=nil{fail(w,400,"invalid_json");return false}
	if err:=d.Decode(new(any));err!=io.EOF{fail(w,400,"invalid_json");return false}
	return true
}
func jobID(w http.ResponseWriter,r *http.Request)(int64,bool){
	id,err:=strconv.ParseInt(r.PathValue("id"),10,64)
	if err!=nil||id<=0{fail(w,400,"invalid_id");return 0,false}
	return id,true
}
func dbError(w http.ResponseWriter,err error){
	switch{
	case errors.Is(err,store.ErrInvalid):fail(w,400,"invalid_request")
	case errors.Is(err,store.ErrTransition):fail(w,409,"invalid_state")
	case errors.Is(err,sql.ErrNoRows):fail(w,404,"not_found")
	default:fail(w,500,"state_error")
	}
}
func(s *Server)repositories(w http.ResponseWriter,r *http.Request){
	out:=make([]repository.Info,0,len(s.repos))
	for _,m:=range s.repos{out=append(out,m.Info())}
	sort.Slice(out,func(i,j int)bool{return out[i].ID<out[j].ID})
	respond(w,200,out)
}
func(s *Server)jobs(w http.ResponseWriter,r *http.Request){
	limit:=100
	if v:=r.URL.Query().Get("limit");v!=""{
		n,err:=strconv.Atoi(v);if err!=nil||n<1||n>1000{fail(w,400,"invalid_limit");return};limit=n
	}
	out,err:=s.state.List(r.Context(),limit);if err!=nil{dbError(w,err);return};respond(w,200,out)
}
func(s *Server)job(w http.ResponseWriter,r *http.Request){
	id,ok:=jobID(w,r);if !ok{return}
	j,err:=s.state.Get(r.Context(),id);if err!=nil{dbError(w,err);return};respond(w,200,j)
}
func(s *Server)submit(w http.ResponseWriter,r *http.Request){
	var spec store.Spec
	if !decode(w,r,&spec){return}
	if spec.EmergencyPoolGUID!=""||(s.emergencyOnly&&(spec.Kind==store.Backup||spec.Kind==store.Prune)){fail(w,400,"ordinary_job_disabled_in_emergency");return}
	m:=s.repos[spec.Repository]
	if m==nil{fail(w,404,"unknown_repository");return}
	if err:=m.ValidateSpec(spec);err!=nil{fail(w,400,"invalid_job");return}
	j,err:=s.state.Enqueue(r.Context(),spec);if err!=nil{dbError(w,err);return};respond(w,202,j)
}
func(s *Server)cancel(w http.ResponseWriter,r *http.Request){
	id,ok:=jobID(w,r);if !ok{return}
	if err:=s.state.RequestCancel(r.Context(),id);err!=nil{dbError(w,err);return}
	respond(w,202,map[string]string{"status":"cancel_requested"})
}
func(s *Server)schedules(w http.ResponseWriter,r *http.Request){
	out,err:=s.state.Schedules(r.Context());if err!=nil{dbError(w,err);return};respond(w,200,out)
}
func(s *Server)putSchedule(w http.ResponseWriter,r *http.Request){
	var v store.Schedule
	if !decode(w,r,&v){return}
	if s.emergencyOnly&&v.Enabled{fail(w,400,"schedules_paused_in_emergency");return}
	if v.ID!=""&&v.ID!=r.PathValue("id"){fail(w,400,"id_mismatch");return}
	v.ID=r.PathValue("id")
	m:=s.repos[v.Repository]
	if m==nil{fail(w,404,"unknown_repository");return}
	if m.Info().RestoreOnly||v.Validate()!=nil||(v.Enabled&&m.ValidateSpec(v.Spec())!=nil){fail(w,400,"invalid_schedule");return}
	if err:=s.state.PutSchedule(r.Context(),v);err!=nil{dbError(w,err);return};respond(w,200,v)
}
func(s *Server)blocks(w http.ResponseWriter,r *http.Request){
	out,err:=s.state.Blocks(r.Context());if err!=nil{dbError(w,err);return};respond(w,200,out)
}
func(s *Server)recover(w http.ResponseWriter,r *http.Request){
	id:=r.PathValue("id")
	if s.repos[id]==nil{fail(w,404,"unknown_repository");return}
	var v struct{Confirmed bool `json:"confirmed"`}
	if !decode(w,r,&v){return}
	if !v.Confirmed{fail(w,400,"exclusive_access_confirmation_required");return}
	j,err:=s.state.EnqueueRecovery(r.Context(),id,true);if err!=nil{dbError(w,err);return};respond(w,202,j)
}

func(s *Server)snapshots(w http.ResponseWriter,r *http.Request){
 id:=r.PathValue("id")
 if s.repos[id]==nil{fail(w,404,"unknown_repository");return}
 result,err:=s.state.SnapshotCatalog(r.Context(),id);if err!=nil{dbError(w,err);return}
 respond(w,200,result)
}
