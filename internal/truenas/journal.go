package truenas

import(
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var repoID=regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$")
var ErrPending=errors.New("pending ZFS snapshot requires operator reconciliation")

type Intent struct{
	Repository string `json:"repository"`
	JobID int64 `json:"job_id"`
	Dataset string `json:"dataset"`
	Name string `json:"name"`
}

func(i Intent)valid()bool{
	return repoID.MatchString(i.Repository)&&i.JobID>0&&validDataset(i.Dataset)&&ownedName.MatchString(i.Name)&&strings.HasPrefix(i.Name,fmt.Sprintf("terabeckup-%d-",i.JobID))
}

type Journal struct{dir string}

func OpenJournal(stateDir string)(*Journal,error){
	abs,err:=filepath.Abs(stateDir);if err!=nil{return nil,err}
	real,err:=filepath.EvalSymlinks(abs);if err!=nil||real!=abs{return nil,errors.New("invalid state directory")}
	info,err:=os.Lstat(abs);if err!=nil||!info.IsDir()||info.Mode().Perm()&0077!=0{return nil,errors.New("private state directory required")}
	dir:=filepath.Join(abs,"zfs-intents")
	if err:=os.Mkdir(dir,0700);err!=nil&&!errors.Is(err,os.ErrExist){return nil,err}
	info,err=os.Lstat(dir);if err!=nil||!info.IsDir()||info.Mode().Perm()&0077!=0{return nil,errors.New("invalid snapshot journal directory")}
	parent,err:=os.Open(abs);if err!=nil{return nil,err}
	err=parent.Sync();parent.Close();if err!=nil{return nil,err}
	return &Journal{dir:dir},nil
}

func(j *Journal)path(repository string)(string,error){
	if !repoID.MatchString(repository){return "",errors.New("invalid repository ID")}
	return filepath.Join(j.dir,repository+".json"),nil
}
func(j *Journal)sync()error{
	d,err:=os.Open(j.dir);if err!=nil{return err};defer d.Close()
	return d.Sync()
}

// One outstanding intent per repo, written and fsynced BEFORE any remote
// mutation. A partial write or crash deliberately leaves a blocking record.
func(j *Journal)Begin(i Intent)error{
	if !i.valid(){return errors.New("invalid snapshot intent")}
	path,_:=j.path(i.Repository)
	f,err:=os.OpenFile(path,os.O_CREATE|os.O_EXCL|os.O_WRONLY,0600)
	if errors.Is(err,os.ErrExist){return ErrPending}
	if err!=nil{return err}
	err=json.NewEncoder(f).Encode(i)
	if err==nil{err=f.Sync()}
	closeErr:=f.Close()
	if err!=nil{return err};if closeErr!=nil{return closeErr}
	return j.sync()
}

func(j *Journal)Pending(repository string)(Intent,bool,error){
	path,err:=j.path(repository);if err!=nil{return Intent{},false,err}
	info,err:=os.Lstat(path)
	if errors.Is(err,os.ErrNotExist){return Intent{},false,nil}
	if err!=nil||!info.Mode().IsRegular()||info.Mode().Perm()&0077!=0||info.Size()>4096{return Intent{},true,ErrPending}
	f,err:=os.Open(path);if err!=nil{return Intent{},true,ErrPending};defer f.Close()
	var i Intent
	d:=json.NewDecoder(io.LimitReader(f,4097));d.DisallowUnknownFields()
	if d.Decode(&i)!=nil||d.Decode(new(any))!=io.EOF||!i.valid()||i.Repository!=repository{return Intent{},true,ErrPending}
	return i,true,nil
}

// Clear only after verified remote absence and serialized exclusive ownership.
func(j *Journal)clear(expected Intent)error{
	got,ok,err:=j.Pending(expected.Repository)
	if err!=nil||!ok||got!=expected{return ErrPending}
	path,_:=j.path(expected.Repository)
	if err:=os.Remove(path);err!=nil{return err}
	return j.sync()
}

// List includes orphan records even if a repository was removed from config.
// Unknown/corrupted entries are not silently ignored.
func(j *Journal)List()([]Intent,error){
	entries,err:=os.ReadDir(j.dir);if err!=nil{return nil,err}
	out:=[]Intent{}
	for _,entry:=range entries{
		name:=entry.Name()
		if !strings.HasSuffix(name,".json"){return nil,ErrPending}
		repo:=strings.TrimSuffix(name,".json")
		i,ok,err:=j.Pending(repo);if err!=nil{return nil,err}
		if !ok{continue}
		out=append(out,i)
	}
	sort.Slice(out,func(a,b int)bool{return out[a].Repository<out[b].Repository})
	return out,nil
}
