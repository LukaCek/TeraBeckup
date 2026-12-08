// Package enrollment stages a new, verified TeraBox login. It never replaces
// a configured account or modifies a repository.
package enrollment

import (
 "bufio"
 "context"
 "encoding/base64"
 "encoding/json"
 "errors"
 "io"
 "os"
 "os/exec"
 "path/filepath"
 "strings"
 "sync"
 "syscall"
 "time"
)

var ErrBusy=errors.New("enrollment already active or staged")
type Status struct{
 State string `json:"state"`
 QR string `json:"qr_png,omitempty"`
}
type Manager struct{
 mu sync.Mutex
 dir,helper string
 status Status
 cancel context.CancelFunc
}
func New(stateDir,helper string)(*Manager,error){
 dir,err:=filepath.Abs(filepath.Join(stateDir,"enrollment"));if err!=nil{return nil,err}
 if err:=os.Mkdir(dir,0700);err!=nil&&!errors.Is(err,os.ErrExist){return nil,err}
 info,err:=os.Lstat(dir);if err!=nil||!info.IsDir()||info.Mode().Perm()&0077!=0{return nil,errors.New("invalid enrollment directory")}
 real,err:=filepath.EvalSymlinks(dir);if err!=nil||real!=dir{return nil,errors.New("invalid enrollment path")}
 m:=&Manager{dir:dir,helper:helper,status:Status{State:"idle"}}
 if _,err:=os.Lstat(filepath.Join(dir,"terabox-enrolled.conf"));err==nil{m.status.State="staged"}else if !errors.Is(err,os.ErrNotExist){return nil,err}
 return m,nil
}
func(m *Manager)Status()Status{m.mu.Lock();defer m.mu.Unlock();return m.status}
func(m *Manager)Cancel(){m.mu.Lock();defer m.mu.Unlock();if m.cancel!=nil{m.cancel();m.status=Status{State:"canceling"}}}
func(m *Manager)Start(parent context.Context)error{
 m.mu.Lock();defer m.mu.Unlock()
 if m.cancel!=nil||m.status.State=="staged"{return ErrBusy}
 if _,err:=os.Lstat(filepath.Join(m.dir,"terabox-enrolled.conf"));!errors.Is(err,os.ErrNotExist){return ErrBusy}
 work,err:=os.MkdirTemp(m.dir,"session-");if err!=nil{return err}
 ctx,cancel:=context.WithTimeout(parent,4*time.Minute)
 m.cancel=cancel;m.status=Status{State:"starting"}
 go m.run(ctx,work,cancel)
 return nil
}
func(m *Manager)run(ctx context.Context,work string,cancel context.CancelFunc){
 defer cancel()
 defer os.RemoveAll(work)
 final:="failed"
 defer func(){m.mu.Lock();defer m.mu.Unlock();if final!="staged"&&ctx.Err()!=nil{final="canceled_or_expired"};m.status=Status{State:final};m.cancel=nil}()
 candidate:=filepath.Join(work,"candidate.conf")
 cmd:=exec.CommandContext(ctx,m.helper,candidate)
 cmd.Dir=work
 cmd.Env=[]string{"PATH=/usr/local/bin:/usr/bin:/bin","HOME="+work,"LANG=C.UTF-8","PYTHONUNBUFFERED=1","RCLONE_CONFIG="+candidate}
 cmd.Stderr=io.Discard
 cmd.SysProcAttr=&syscall.SysProcAttr{Setpgid:true}
 cmd.Cancel=func()error{err:=syscall.Kill(-cmd.Process.Pid,syscall.SIGKILL);if errors.Is(err,syscall.ESRCH){return os.ErrProcessDone};return err}
 cmd.WaitDelay=5*time.Second
 pipe,err:=cmd.StdoutPipe();if err!=nil{return}
 if err:=cmd.Start();err!=nil{return}
 scanner:=bufio.NewScanner(pipe);scanner.Buffer(make([]byte,4096),512*1024)
 confirmed:=false
 for scanner.Scan(){
  var ev struct{State string `json:"state"`;QR string `json:"qr_png"`}
  if json.Unmarshal(scanner.Bytes(),&ev)!=nil{continue}
  m.mu.Lock()
  if ctx.Err()==nil{
   switch ev.State{
   case "scan":
    b,err:=base64.StdEncoding.DecodeString(ev.QR)
    if err==nil&&len(b)>8&&len(b)<=256*1024&&string(b[:8])=="\x89PNG\r\n\x1a\n"{m.status=Status{State:"scan",QR:ev.QR}}
   case "verifying":m.status=Status{State:"verifying"}
   case "verified":confirmed=true;m.status=Status{State:"verifying"}
   }
  }
  m.mu.Unlock()
 }
 if scanner.Err()!=nil{cancel();pipe.Close()}
 err=cmd.Wait()
 if ctx.Err()!=nil{final="canceled_or_expired";return}
 if err!=nil||!confirmed{return}
 info,err:=os.Lstat(candidate)
 if err!=nil||!info.Mode().IsRegular()||info.Mode().Perm()&0077!=0||info.Size()<=0||info.Size()>64*1024{return}
 f,err:=os.Open(candidate);if err!=nil{return}
 b,err:=io.ReadAll(io.LimitReader(f,65537));f.Close()
 if err!=nil||!strings.HasPrefix(string(b),"[terabox]\n")||len(b)>65536{return}
 // Hold lock across the final cancellation check and atomic no-overwrite link.
 m.mu.Lock();defer m.mu.Unlock()
 if ctx.Err()!=nil{final="canceled_or_expired";return}
 if err:=os.Link(candidate,filepath.Join(m.dir,"terabox-enrolled.conf"));err!=nil{return}
 final="staged"
 d,err:=os.Open(m.dir);if err==nil{_ = d.Sync();d.Close()}
}
