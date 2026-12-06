package config
import("encoding/json";"os";"path/filepath";"testing";"github.com/LukaCek/TeraBeckup/internal/repository")
func TestPrivateConfigAndOverlap(t *testing.T){
	root:=t.TempDir()
	path:=filepath.Join(root,"engine.json");token:=filepath.Join(root,"api.token");state:=filepath.Join(root,"state")
	if err:=os.WriteFile(token,[]byte("0123456789abcdef0123456789abcdef\n"),0600);err!=nil{t.Fatal(err)}
	c:=Config{Version:1,TokenFile:token,Repositories:[]repository.Config{{ID:"test",Location:filepath.Join(root,"repo"),PasswordFile:filepath.Join(root,"password"),SourceRoots:[]string{filepath.Join(root,"source")},RestoreRoot:filepath.Join(root,"restore")}}}
	write:=func(){t.Helper();b,err:=json.Marshal(c);if err!=nil{t.Fatal(err)};if err:=os.WriteFile(path,b,0600);err!=nil{t.Fatal(err)}}
	write()
	if _,v,err:=Load(path,state);err!=nil||len(v)!=32{t.Fatal(err)}
	if err:=os.Chmod(token,0644);err!=nil{t.Fatal(err)}
	if _,_,err:=Load(path,state);err==nil{t.Fatal("public token accepted")}
	if err:=os.Chmod(token,0600);err!=nil{t.Fatal(err)}
	c.Repositories[0].SourceRoots=[]string{root};write()
	if _,_,err:=Load(path,state);err==nil{t.Fatal("overlapping source accepted")}
}
