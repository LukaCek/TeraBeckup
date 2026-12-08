package enrollment

import("context";"os";"path/filepath";"testing";"time";"errors")
func TestStagingAndNoReplacement(t *testing.T){
 root:=t.TempDir();helper:=filepath.Join(root,"helper")
 script:="#!/bin/sh\numask 077\nprintf '[terabox]\\ntype = terabox\\ncookie = synthetic\\n' > \"$1\"\nprintf '%s\\n' '{\"state\":\"verified\"}'\n"
 if err:=os.WriteFile(helper,[]byte(script),0700);err!=nil{t.Fatal(err)}
 m,err:=New(root,helper);if err!=nil{t.Fatal(err)}
 if err:=m.Start(context.Background());err!=nil{t.Fatal(err)}
 deadline:=time.Now().Add(5*time.Second)
 for time.Now().Before(deadline)&&m.Status().State!="staged"{time.Sleep(10*time.Millisecond)}
 if m.Status().State!="staged"{t.Fatal(m.Status())}
 if err:=m.Start(context.Background());!errors.Is(err,ErrBusy){t.Fatal(err)}
 b,err:=os.ReadFile(filepath.Join(root,"enrollment","terabox-enrolled.conf"));if err!=nil||len(b)==0{t.Fatal(err)}
 m,err=New(root,helper);if err!=nil||m.Status().State!="staged"{t.Fatal(err)}
}
func TestCancelDoesNotPublish(t *testing.T){
 root:=t.TempDir();helper:=filepath.Join(root,"helper")
 if err:=os.WriteFile(helper,[]byte("#!/bin/sh\nsleep 30\n"),0700);err!=nil{t.Fatal(err)}
 m,err:=New(root,helper);if err!=nil{t.Fatal(err)}
 if err:=m.Start(context.Background());err!=nil{t.Fatal(err)}
 m.Cancel()
 deadline:=time.Now().Add(5*time.Second)
 for time.Now().Before(deadline)&&m.Status().State!="canceled_or_expired"{time.Sleep(10*time.Millisecond)}
 if m.Status().State!="canceled_or_expired"{t.Fatal(m.Status())}
 if _,err:=os.Stat(filepath.Join(root,"enrollment","terabox-enrolled.conf"));!errors.Is(err,os.ErrNotExist){t.Fatal(err)}
}
