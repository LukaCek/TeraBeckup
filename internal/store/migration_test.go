package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func TestUpgradeFromSchemaOne(t *testing.T){
	dir:=filepath.Join(t.TempDir(),"state")
	if err:=os.Mkdir(dir,0700);err!=nil{t.Fatal(err)}
	path:=filepath.Join(dir,"engine.sqlite")
	f,err:=os.OpenFile(path,os.O_CREATE|os.O_EXCL|os.O_RDWR,0600);if err!=nil{t.Fatal(err)};f.Close()
	db,err:=sql.Open("sqlite3",path);if err!=nil{t.Fatal(err)}
	if _,err:=db.Exec(schema);err!=nil{db.Close();t.Fatal(err)}
	if _,err:=db.Exec("INSERT INTO jobs(repository,kind,state,created_at) VALUES('test','check','queued',1)");err!=nil{db.Close();t.Fatal(err)}
	if err:=db.Close();err!=nil{t.Fatal(err)}
	s:=openTest(t,dir)
	j,ok,err:=s.Claim(context.Background())
	if err!=nil||!ok||j.ID!=1||j.Spec.Repository!="test"||j.CancelRequested||j.RecoveryCheck||j.OutputSnapshot!=""{t.Fatal(j,ok,err)}
}
