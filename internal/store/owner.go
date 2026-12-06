package store

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

var ErrOwnerBusy=errors.New("another engine process owns the state directory")

// Owner is an advisory OS lock for the one engine service process. The state
// directory must be on a local filesystem. It does not lock remote repositories
// against outside tools or establish that a previous child process has exited.
type Owner struct{file *os.File}

func(s *Store) AcquireOwner()(*Owner,error){
	path:=filepath.Join(s.dir,"engine.lock")
	f,err:=os.OpenFile(path,os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW,0600)
	if err!=nil{return nil,err}
	info,err:=f.Stat()
	if err!=nil||!info.Mode().IsRegular()||info.Mode().Perm()&0077!=0{f.Close();return nil,errors.New("invalid engine lock file")}
	if err:=syscall.Flock(int(f.Fd()),syscall.LOCK_EX|syscall.LOCK_NB);err!=nil{
		f.Close()
		if errors.Is(err,syscall.EWOULDBLOCK){return nil,ErrOwnerBusy}
		return nil,err
	}
	return &Owner{file:f},nil
}

func(o *Owner)Close()error{return o.file.Close()}
