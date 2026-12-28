package truenas
import("testing";"github.com/LukaCek/TeraBeckup/internal/repository")
func TestSettingsRequireExplicitSelection(t *testing.T){
	r:=repository.Config{ID:"test",SourceRoots:[]string{"/mnt/tank/photos"},RestoreRoot:"/restore",Location:"rclone:terabox:demo/repo"}
	s:=Settings{EnableSnapshots:true,Selections:map[string]Selection{"test":{Dataset:"tank/photos",Source:"/mnt/tank/photos",PoolGUID:"123"}}}
	if err:=s.Validate([]repository.Config{r});err!=nil{t.Fatal(err)}
	s.EnableSnapshots=false;if s.Validate([]repository.Config{r})==nil{t.Fatal("implicit mode")}
	s.EnableSnapshots=true;r.SourceRoots=append(r.SourceRoots,"/mnt/tank/other");if s.Validate([]repository.Config{r})==nil{t.Fatal("extra root")}
	r.SourceRoots=r.SourceRoots[:1];r.RestoreRoot="/mnt/tank/photos/restore";if s.Validate([]repository.Config{r})==nil{t.Fatal("restore overlap")}
}

func TestEmergencySettingsRequireExplicitRoots(t *testing.T){
 r:=repository.Config{ID:"test",SourceRoots:[]string{"/mnt/tank/photos"},RestoreRoot:"/restore",Location:"rclone:terabox:demo/repo",PasswordFile:"/work/pass",RcloneConfig:"/work/rclone"}
 s:=Settings{EnableSnapshots:true,Selections:map[string]Selection{"test":{Dataset:"tank/photos",Source:"/mnt/tank/photos",PoolGUID:"123"}},EmergencySelections:map[string][]Selection{"test":{{Dataset:"tank/docs",Source:"/mnt/tank/docs",PoolGUID:"123"}}}}
 if s.Validate([]repository.Config{r})==nil{t.Fatal("emergency settings accepted without mode")}
 s.EmergencyMode=true
 if err:=s.Validate([]repository.Config{r});err!=nil{t.Fatal(err)}
 if got:=s.EmergencyFor("test");len(got)!=1||got[0].Dataset!="tank/docs"{t.Fatal(got)}
 s.EmergencySelections["test"]=append(s.EmergencySelections["test"],s.EmergencySelections["test"][0])
 if s.Validate([]repository.Config{r})==nil{t.Fatal("duplicate dataset")}
}
