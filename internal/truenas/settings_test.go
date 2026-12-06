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
