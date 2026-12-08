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
	if _,err:=s.Enqueue(context.Background(),Spec{Repository:"test",Kind:Catalog});err!=nil{t.Fatal("schema one must upgrade all the way to five",err)}
}

func TestUpgradeFourPreservesRecoveryAndHistory(t *testing.T){
 dir:=filepath.Join(t.TempDir(),"state");if err:=os.Mkdir(dir,0700);err!=nil{t.Fatal(err)}
 path:=filepath.Join(dir,"engine.sqlite")
 f,err:=os.OpenFile(path,os.O_CREATE|os.O_EXCL|os.O_RDWR,0600);if err!=nil{t.Fatal(err)};f.Close()
 db,err:=sql.Open("sqlite3",path);if err!=nil{t.Fatal(err)}
 for _,q:=range []string{schema,schema2,schema3,schema4,
 "INSERT INTO jobs(id,repository,kind,state,created_at,finished_at,result_code,progress_fraction,bytes_done,total_bytes) VALUES(7,'test','backup','failed',1,2,'restic_failed',0.5,50,100)",
 "INSERT INTO repository_blocks(repository,job_id,reason,since_ms) VALUES('test',7,'restic_failed',2)",
 "INSERT INTO jobs(id,repository,kind,state,created_at,recovery_check) VALUES(8,'test','check','queued',3,1)",
 "INSERT INTO schedules(id,repository,source,interval_ms,next_due_ms,enabled) VALUES('daily','test','/data',60000,100,0)"}{if _,err:=db.Exec(q);err!=nil{db.Close();t.Fatal(err)}}
 db.Close()
 s:=openTest(t,dir);ctx:=context.Background()
 j,err:=s.Get(ctx,7);if err!=nil||j.Progress.BytesDone!=50||j.State!=Failed||j.ResultCode!="restic_failed"{t.Fatal(j,err)}
 blocks,err:=s.Blocks(ctx);if err!=nil||len(blocks)!=1||blocks[0].JobID!=7{t.Fatal(blocks,err)}
 schedules,err:=s.Schedules(ctx);if err!=nil||len(schedules)!=1{t.Fatal(schedules,err)}
 j,ok,err:=s.Claim(ctx);if err!=nil||!ok||j.ID!=8||!j.RecoveryCheck{t.Fatal(j,ok,err)}
 if err:=s.Finish(ctx,j.ID,Succeeded,"ok");err!=nil{t.Fatal(err)}
 c,err:=s.Enqueue(ctx,Spec{Repository:"test",Kind:Catalog});if err!=nil||c.ID<=8{t.Fatal(c,err)}
}
